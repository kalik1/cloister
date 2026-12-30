package metal

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/nodeapproval"
)

// approvalReconciler keeps a machine for each NodeApproval that counts, leaves the kickstart for the boot server, and
// shows how far the machine is. It makes no approval and changes no spec: k4all's operator does.
type approvalReconciler struct {
	client client.Client
	// live reads without the cache: whether a machine is free is decided on what the API server says now.
	live      client.Reader
	namespace string
	now       func() time.Time
}

// NewApprovalReconciler makes the controller of the NodeApprovals. live reads straight from the API server.
func NewApprovalReconciler(c client.Client, live client.Reader, namespace string, now func() time.Time) reconcile.Reconciler {
	return &approvalReconciler{client: c, live: live, namespace: namespace, now: now}
}

func (r *approvalReconciler) setup(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).Named("nodeapproval").
		For(&k4allv1.NodeApproval{}).
		Watches(&v1alpha1.Host{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []reconcile.Request {
			var out []reconcile.Request
			if h, ok := o.(*v1alpha1.Host); ok && h.Status.K4all != nil {
				// Also when that approval is gone: then the host is freed.
				out = append(out, r.request(h.Status.K4all.Approval))
			}
			return append(out, r.all(ctx, func(a *k4allv1.NodeApproval) bool { return a.Spec.HostName == o.GetName() })...)
		})).
		Watches(&v1alpha1.BootMedia{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, _ client.Object) []reconcile.Request {
			return r.all(ctx, func(*k4allv1.NodeApproval) bool { return true })
		})).
		Complete(r)
}

func (r *approvalReconciler) request(name string) reconcile.Request {
	return reconcile.Request{NamespacedName: types.NamespacedName{Namespace: r.namespace, Name: name}}
}

func (r *approvalReconciler) all(ctx context.Context, wanted func(*k4allv1.NodeApproval) bool) []reconcile.Request {
	list := &k4allv1.NodeApprovalList{}
	if err := r.client.List(ctx, list, client.InNamespace(r.namespace)); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "cannot list the approvals of nodes")
		return nil
	}
	var out []reconcile.Request
	for i := range list.Items {
		if a := &list.Items[i]; !a.Status.Phase.Ended() && wanted(a) || a.Status.Phase == k4allv1.ApprovalInstalled && wanted(a) {
			out = append(out, r.request(a.Name))
		}
	}
	return out
}

func (r *approvalReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.Namespace != r.namespace {
		return ctrl.Result{}, nil
	}
	a := &k4allv1.NodeApproval{}
	err := r.live.Get(ctx, req.NamespacedName, a)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	gone := err != nil
	hosts := &v1alpha1.HostList{}
	if err := r.live.List(ctx, hosts, client.InNamespace(r.namespace)); err != nil {
		return ctrl.Result{}, err
	}
	// A host kept for an approval that is gone, was made again, or names another machine now.
	var mine *v1alpha1.Host
	for i := range hosts.Items {
		h := &hosts.Items[i]
		if h.Name == a.Spec.HostName {
			mine = h
		}
		if h.Status.K4all == nil || h.Status.K4all.Approval != req.Name {
			continue
		}
		if gone || !hoststate.HeldFor(h, a.UID) || h.Name != a.Spec.HostName {
			if err := r.free(ctx, h); err != nil {
				return again(err)
			}
		}
	}
	if gone {
		return ctrl.Result{}, nil
	}
	before := a.DeepCopy()
	if err := r.follow(ctx, a, mine); err != nil {
		return again(err)
	}
	a.Status.ObservedGeneration = a.Generation
	if !equality.Semantic.DeepEqual(before.Status, a.Status) {
		// With the version that was read: what the boot server or k4all's operator wrote since stays.
		if err := r.client.Status().Update(ctx, a); err != nil {
			return again(err)
		}
	}
	if a.Status.Phase == k4allv1.ApprovalFailed {
		return ctrl.Result{}, nil
	}
	return ctrl.Result{RequeueAfter: hostInterval}, nil
}

// again tries at once after a write that was too late, and reports every other error.
func again(err error) (ctrl.Result, error) {
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}
	return ctrl.Result{}, client.IgnoreNotFound(err)
}

// follow brings the host and the approval's status together. h is nil when there is no such host.
func (r *approvalReconciler) follow(ctx context.Context, a *k4allv1.NodeApproval, h *v1alpha1.Host) error {
	s := &a.Status
	if h != nil && hoststate.HeldFor(h, a.UID) && hoststate.K4allStep(h) != v1alpha1.K4allAccepted {
		return r.show(ctx, a, h)
	}
	switch {
	case s.Phase.Ended():
		return nil
	case s.FetchedAt != nil:
		if h != nil && hoststate.HeldFor(h, a.UID) {
			return r.halfHandedOver(ctx, a, h)
		}
		s.Phase, s.Message = k4allv1.ApprovalFailed, "The machine started from a boot media again, or its host was deleted, before k4all was installed."
		return nil
	case nodeapproval.Ended(a, r.now()):
		s.Phase = k4allv1.ApprovalFailed
		s.Message = "The approval ended before the machine asked for its data. Nothing was erased."
		return r.drop(ctx, a, h)
	case h == nil:
		s.Phase, s.Message = k4allv1.ApprovalRefused, "There is no host "+a.Spec.HostName+"."
		return nil
	}
	why, kickstart, err := r.refusal(ctx, a, h)
	if err != nil {
		return err
	}
	if why != "" {
		s.Phase, s.Message, s.Progress = k4allv1.ApprovalRefused, "Refused, and nothing was given to the machine: "+why+".", 0
		return r.drop(ctx, a, h)
	}
	if !hoststate.HeldFor(h, a.UID) {
		hoststate.TakeForK4all(h, a.Name, a.UID, a.Spec.Installer.Release, r.now())
	}
	s.Phase, s.Message = k4allv1.ApprovalAccepted, "The machine is kept for this node and asks for its installer in a moment."
	if ready := meta.FindStatusCondition(s.Conditions, k4allv1.ConditionInstallerReady); ready == nil || ready.Status != "True" {
		s.Message = "Waiting for the boot server to fetch the installer of k4all " + a.Spec.Installer.Release + "."
		if ready != nil {
			s.Message = ready.Message
		}
	}
	h.Status.K4all.Release = a.Spec.Installer.Release
	hoststate.K4allSay(h, "Approved as a node of the cluster that Cloister runs on. "+s.Message)
	// This write carries the version that was read, and the API server refuses a host that is approved for hosted
	// clusters or claimed by a pool: of all that want the machine at this moment, one gets it.
	if err := r.write(ctx, h); err != nil {
		if apierrors.IsInvalid(err) {
			return apierrors.NewConflict(v1alpha1.GroupVersion.WithResource("hosts").GroupResource(), h.Name, err)
		}
		return err
	}
	return r.leave(ctx, a, h, kickstart)
}

// halfHandedOver ends an approval that the boot server used up and never finished: it writes the approval first, and the
// host a moment later. When it stopped in between, nobody can tell whether the machine got something.
func (r *approvalReconciler) halfHandedOver(ctx context.Context, a *k4allv1.NodeApproval, h *v1alpha1.Host) error {
	if r.now().Sub(a.Status.FetchedAt.Time) <= hoststate.FirstWordWithin {
		return nil
	}
	hoststate.K4allGo(h, v1alpha1.K4allFailed, "The boot server was interrupted while it handed over the join data. Nothing was erased.", r.now())
	if err := r.write(ctx, h); err != nil {
		return err
	}
	if err := hostrecord.DropKickstart(ctx, r.client, h, a.UID); err != nil {
		return err
	}
	return r.show(ctx, a, h)
}

// refusal is why the machine cannot be a node now, and the kickstart when it can.
func (r *approvalReconciler) refusal(ctx context.Context, a *k4allv1.NodeApproval, h *v1alpha1.Host) (string, []byte, error) {
	m := &v1alpha1.BootMedia{}
	if err := r.live.Get(ctx, client.ObjectKey{Namespace: r.namespace, Name: h.Status.BootMedia}, m); apierrors.IsNotFound(err) || h.Status.BootMedia == "" {
		m = nil
	} else if err != nil {
		return "", nil, err
	}
	record, err := hostrecord.Load(ctx, r.live, h)
	if err != nil {
		return "", nil, err
	}
	if why := nodeapproval.Refusal(h, a, nodeapproval.Start{From: record.StartedFrom, MediaUID: record.MediaUID}, m, r.now()); why != "" {
		return why, nil, nil
	}
	if h.Status.Start == "" || h.Status.Start != a.Spec.Start {
		return "the machine started again since it was approved; look at it and approve it again", nil, nil
	}
	if hoststate.Silent(h, r.now()) {
		return "the machine is off or runs something else; start it from a boot media and approve it again", nil, nil
	}
	secret := &corev1.Secret{}
	if err := r.live.Get(ctx, client.ObjectKey{Namespace: r.namespace, Name: a.Spec.KickstartSecretName}, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return "there is no Secret " + a.Spec.KickstartSecretName + " with its kickstart", nil, nil
		}
		return "", nil, err
	}
	kickstart := secret.Data[k4allv1.KickstartKey]
	if err := nodeapproval.CheckKickstart(kickstart); err != nil {
		return err.Error(), nil, nil
	}
	return "", kickstart, nil
}

// leave puts the kickstart where the boot server can read it: that one may read no Secret but its own.
func (r *approvalReconciler) leave(ctx context.Context, a *k4allv1.NodeApproval, h *v1alpha1.Host, kickstart []byte) error {
	have, err := hostrecord.LoadInstall(ctx, r.live, h)
	if err != nil || have.For(a.UID, a.Generation) && bytes.Equal(have.Kickstart, kickstart) {
		return err
	}
	err = hostrecord.SaveInstall(ctx, r.client, h, hostrecord.Install{
		Task: rand.Text(), Approval: &hostrecord.Approval{UID: a.UID, Generation: a.Generation}, Kickstart: kickstart,
	})
	if err != nil {
		return fmt.Errorf("leave the kickstart for the host %s: %w", h.Name, err)
	}
	return nil
}

// drop frees the host of an approval that gives it nothing, and removes the kickstart that waited for it.
func (r *approvalReconciler) drop(ctx context.Context, a *k4allv1.NodeApproval, h *v1alpha1.Host) error {
	if h == nil {
		return nil
	}
	if hoststate.HeldFor(h, a.UID) {
		return r.free(ctx, h)
	}
	return hostrecord.DropKickstart(ctx, r.client, h, a.UID)
}

func (r *approvalReconciler) free(ctx context.Context, h *v1alpha1.Host) error {
	uid := h.Status.K4all.ApprovalUID
	if hoststate.LeaveK4all(h) {
		if err := r.write(ctx, h); err != nil {
			return err
		}
	}
	// After that write the boot server gives the kickstart to nobody, so the order is safe.
	return hostrecord.DropKickstart(ctx, r.client, h, uid)
}

func (r *approvalReconciler) write(ctx context.Context, h *v1alpha1.Host) error {
	hoststate.SetPhase(h, r.now())
	was := &v1alpha1.Host{}
	if err := r.live.Get(ctx, client.ObjectKeyFromObject(h), was); err != nil {
		return err
	}
	if was.ResourceVersion == h.ResourceVersion && equality.Semantic.DeepEqual(was.Status, h.Status) {
		return nil
	}
	return r.client.Status().Update(ctx, h)
}

// show copies how far the machine is into the approval, and the word that its node is Ready into the host.
func (r *approvalReconciler) show(ctx context.Context, a *k4allv1.NodeApproval, h *v1alpha1.Host) error {
	s := &a.Status
	if ready := meta.FindStatusCondition(s.Conditions, k4allv1.ConditionNodeReady); ready != nil && ready.Status == "True" &&
		hoststate.K4allJoin(h, ready.Message, r.now()) {
		if err := r.write(ctx, h); err != nil {
			return err
		}
	}
	hoststate.SetPhase(h, r.now())
	s.Progress = h.Status.Progress
	switch hoststate.K4allStep(h) {
	case v1alpha1.K4allFetched, v1alpha1.K4allStarting, v1alpha1.K4allInstalling:
		s.Phase = k4allv1.ApprovalInstalling
	case v1alpha1.K4allInstalled, v1alpha1.K4allJoined:
		s.Phase = k4allv1.ApprovalInstalled
	case v1alpha1.K4allFailed:
		s.Phase = k4allv1.ApprovalFailed
	}
	s.Message = h.Status.Message
	return nil
}
