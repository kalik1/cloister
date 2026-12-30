package metal

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
)

const (
	// hostInterval is how often a Host is looked at when nothing happens: a machine that goes silent makes no event.
	hostInterval = time.Minute
	capiGroup    = "cluster.x-k8s.io"
)

// hostReconciler derives the phase of each Host, finds its node, and talks to its baseboard controller.
type hostReconciler struct {
	client client.Client
	// live reads without the cache: Secrets, and the machine that uses a host before it is declared gone.
	live      client.Reader
	namespace string
	now       func() time.Time
	dial      func(address, user, password string, insecure bool) (controller, error)
	// claimsRest leaves the claims of hosts alone (Options.HostedClustersOff).
	claimsRest bool
}

func (r *hostReconciler) setup(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).Named("host").For(&v1alpha1.Host{}).Complete(r)
}

func (r *hostReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	h := &v1alpha1.Host{}
	if err := r.client.Get(ctx, req.NamespacedName, h); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if h.Namespace != r.namespace {
		return ctrl.Result{}, nil
	}
	if !h.DeletionTimestamp.IsZero() && h.Status.ClaimedBy == nil {
		if err := hostrecord.Forget(ctx, r.client, h); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, r.finalizer(ctx, h, controllerutil.RemoveFinalizer)
	}
	if h.DeletionTimestamp.IsZero() {
		if err := r.finalizer(ctx, h, controllerutil.AddFinalizer); err != nil {
			return ctrl.Result{}, err
		}
	}

	if err := r.settle(ctx, h); err != nil {
		return ctrl.Result{}, err
	}
	before := h.DeepCopy()
	released, err := r.followClaim(ctx, h)
	if err != nil {
		return ctrl.Result{}, err
	}
	hoststate.StopUnheardK4all(h, r.now())
	if err := r.baseboard(ctx, h); err != nil {
		return ctrl.Result{}, err
	}
	hoststate.SetPhase(h, r.now())
	if c := h.Status.ClaimedBy; c != nil && !h.DeletionTimestamp.IsZero() {
		h.Status.Message = fmt.Sprintf("Waiting to be deleted: it still runs a node of %s. Scale down the pool %s first.", c.Cluster, c.Pool)
	}
	if !equality.Semantic.DeepEqual(before.Status, h.Status) {
		// The resource version goes with it: a claim or a report since the read above wins, and this runs again.
		if err := r.client.Status().Update(ctx, h); err != nil {
			if apierrors.IsConflict(err) {
				return ctrl.Result{RequeueAfter: time.Second}, nil
			}
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
	}
	if released {
		// After the release is written nobody can take the data any more, so the order is safe.
		if err := hostrecord.DeleteInstall(ctx, r.client, h); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: hostInterval}, nil
}

// settle removes what a release left on a host that a person approved again.
func (r *hostReconciler) settle(ctx context.Context, h *v1alpha1.Host) error {
	next := h.DeepCopy()
	if !hoststate.Settle(next) {
		return nil
	}
	if err := r.client.Patch(ctx, next, client.MergeFromWithOptions(h, client.MergeFromWithOptimisticLock{})); err != nil {
		return err
	}
	h.ObjectMeta = next.ObjectMeta
	return nil
}

func (r *hostReconciler) finalizer(ctx context.Context, h *v1alpha1.Host, change func(client.Object, string) bool) error {
	next := h.DeepCopy()
	if !change(next, v1alpha1.Finalizer) {
		return nil
	}
	if err := r.client.Patch(ctx, next, client.MergeFromWithOptions(h, client.MergeFromWithOptimisticLock{})); err != nil {
		return client.IgnoreNotFound(err)
	}
	h.ObjectMeta = next.ObjectMeta
	return nil
}

// followClaim looks whether the node joined, and takes the host back when its machine was removed without the driver
// (a namespace that was deleted by force).
func (r *hostReconciler) followClaim(ctx context.Context, h *v1alpha1.Host) (released bool, err error) {
	claim := h.Status.ClaimedBy
	if claim == nil || r.claimsRest {
		return false, nil
	}
	machine := &infrav1.CloisterMachine{}
	err = r.live.Get(ctx, client.ObjectKey{Namespace: claim.Namespace, Name: claim.Machine}, machine)
	if apierrors.IsNotFound(err) {
		if err := suspend(ctx, r.client, h); err != nil {
			return false, err
		}
		hoststate.Release(h)
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("the machine of the host %s: %w", h.Name, err)
	}
	if meta.IsStatusConditionTrue(h.Status.Conditions, hoststate.ConditionJoined) {
		return false, nil
	}
	for _, o := range machine.OwnerReferences {
		gv, err := schema.ParseGroupVersion(o.APIVersion)
		if err != nil || gv.Group != capiGroup || o.Kind != "Machine" {
			continue
		}
		owner := &unstructured.Unstructured{}
		owner.SetGroupVersionKind(gv.WithKind(o.Kind))
		if err := r.live.Get(ctx, client.ObjectKey{Namespace: claim.Namespace, Name: o.Name}, owner); err != nil {
			return false, client.IgnoreNotFound(err)
		}
		if node, _, _ := unstructured.NestedString(owner.Object, "status", "nodeRef", "name"); node != "" {
			hoststate.Joined(h, node)
		}
	}
	return false, nil
}
