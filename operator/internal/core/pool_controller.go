package core

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// PoolReconciler turns NodePools into Cluster API MachineDeployments.
type PoolReconciler struct {
	client.Client
	// Reader reads straight from the API server. The machine templates are read with it: their kind may be another
	// Cluster API provider's. Through the manager's client the first read of a kind starts a watch on it in every
	// namespace. The controller has the right to such a kind in the namespaces of its clusters only, so that watch
	// never starts, and the read waits for it without end.
	Reader  client.Reader
	Options Options
	Events  events.EventRecorder
}

func (r *PoolReconciler) setup(mgr ctrl.Manager) error {
	matching := func(match func(p *v1.NodePool, o client.Object) bool) handler.EventHandler {
		return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []reconcile.Request {
			l := &v1.NodePoolList{}
			if err := r.List(ctx, l); err != nil {
				log.FromContext(ctx).Error(err, "list the NodePools after a change of what they depend on")
				return nil
			}
			var out []reconcile.Request
			for i := range l.Items {
				if match(&l.Items[i], o) {
					out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&l.Items[i])})
				}
			}
			return out
		})
	}
	c, err := ctrl.NewControllerManagedBy(mgr).Named("nodepool").
		WithOptions(controller.Options{MaxConcurrentReconciles: r.Options.Concurrency}).
		For(&v1.NodePool{}).
		Watches(&v1.HostedCluster{}, matching(func(p *v1.NodePool, o client.Object) bool { return p.Spec.ClusterName == o.GetName() })).
		Watches(&v1.NodeProvider{}, matching(func(p *v1.NodePool, o client.Object) bool { return p.Spec.Provider == o.GetName() })).
		Watches(&infrav1.CloisterMachine{}, toPool()).
		Build(r)
	if err != nil {
		return err
	}
	return mgr.Add(&lateWatches{cache: mgr.GetCache(), client: mgr.GetClient(), controller: c, handler: toPool(),
		kinds: lateKinds(gvkMachineDeployment, gvkMachine)})
}

// poolRun is one look at one pool.
type poolRun struct {
	*PoolReconciler
	pool     *v1.NodePool
	hc       *v1.HostedCluster
	provider *v1.NodeProvider
	md       *unstructured.Unstructured
	waiting  bool
	// phaseEvent tells about a new phase. nil: the phase is the same.
	phaseEvent func()
}

func (r *poolRun) event(kind, reason, action, format string, args ...any) {
	r.Events.Eventf(r.pool, nil, kind, reason, action, format, args...)
}

// Reconcile takes one NodePool a step further.
func (r *PoolReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	p := &v1.NodePool{}
	if err := r.Get(ctx, req.NamespacedName, p); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	run := &poolRun{PoolReconciler: r, pool: p}
	before := p.DeepCopy()
	if !p.DeletionTimestamp.IsZero() {
		gone, err := run.remove(ctx)
		if err != nil || gone {
			return ctrl.Result{}, err
		}
		p.Status.Phase, p.Status.Message = v1.PoolDeleting, "Removing the nodes"
		if err := run.observe(ctx); err != nil {
			return ctrl.Result{}, err
		}
		if err := run.writeStatus(ctx, before); err != nil {
			return retryConflict(err)
		}
		return ctrl.Result{RequeueAfter: soon}, nil
	}
	if !controllerutil.ContainsFinalizer(p, v1.Finalizer) {
		old := p.DeepCopy()
		controllerutil.AddFinalizer(p, v1.Finalizer)
		if err := r.Patch(ctx, p, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{})); err != nil {
			return ctrl.Result{}, err
		}
		before = p.DeepCopy()
	}
	stepErr := run.steps(ctx)
	if errors.Is(stepErr, errNotYet) {
		run.waiting = true
	}
	if apierrors.IsConflict(stepErr) {
		return retryConflict(stepErr)
	}
	if err := run.observe(ctx); err != nil {
		return ctrl.Result{}, errors.Join(stepErr, err)
	}
	run.finishStatus(before, stepErr)
	if err := run.writeStatus(ctx, before); err != nil {
		return retryConflict(err)
	}
	if run.phaseEvent != nil {
		run.phaseEvent()
	}
	if stepErr != nil && !isSpecError(stepErr) && !errors.Is(stepErr, errNotYet) {
		return ctrl.Result{}, stepErr
	}
	if run.waiting || p.Status.Phase != v1.PoolReady {
		return ctrl.Result{RequeueAfter: soon}, nil
	}
	return ctrl.Result{RequeueAfter: settled}, nil
}

func (r *poolRun) writeStatus(ctx context.Context, before *v1.NodePool) error {
	if reflect.DeepEqual(before.Status, r.pool.Status) {
		return nil
	}
	return r.Status().Update(ctx, r.pool)
}

// steps brings the pool towards its spec.
func (r *poolRun) steps(ctx context.Context) error {
	p := r.pool
	if p.Namespace != v1.ControlPlaneNamespace(p.Spec.ClusterName) {
		return &specError{Field: "metadata.namespace", Text: fmt.Sprintf("the pools of %s live in the namespace %s", p.Spec.ClusterName, v1.ControlPlaneNamespace(p.Spec.ClusterName))}
	}
	hc := &v1.HostedCluster{}
	if err := r.Get(ctx, client.ObjectKey{Name: p.Spec.ClusterName}, hc); err != nil {
		if absent(err) {
			return &specError{Field: "clusterName", Text: fmt.Sprintf("there is no HostedCluster %s", p.Spec.ClusterName)}
		}
		return err
	}
	r.hc = hc
	if !hc.DeletionTimestamp.IsZero() {
		return nil
	}
	r.md = newObject(gvkMachineDeployment, p.Namespace, p.Name)
	if err := r.Get(ctx, client.ObjectKeyFromObject(r.md), r.md); err != nil {
		if !absent(err) {
			return err
		}
		r.md = nil
	}
	if err := r.machineRequests(ctx); err != nil {
		return err
	}
	if p.Spec.Paused || hc.Spec.Paused {
		return r.pauseDeployment(ctx)
	}
	provider := &v1.NodeProvider{}
	if err := r.Get(ctx, client.ObjectKey{Name: p.Spec.Provider}, provider); err != nil {
		if absent(err) {
			return &specError{Field: "provider", Text: fmt.Sprintf("there is no NodeProvider %s", p.Spec.Provider)}
		}
		return err
	}
	r.provider = provider
	if r.md == nil {
		// Pools that run already keep running, whatever happens to the provider.
		if provider.Spec.Enabled != nil && !*provider.Spec.Enabled {
			return &specError{Field: "provider", Text: fmt.Sprintf("the provider %s is turned off", provider.Name)}
		}
		if !provider.Status.Ready {
			r.waiting = true
			return &specError{Field: "provider", Text: fmt.Sprintf("the provider %s cannot be used: %s", provider.Name, conditionText(provider.Status.Conditions, v1.ConditionProviderReady, "it was not checked yet"))}
		}
	}
	params, err := ValidatePool(p, hc, provider)
	if err != nil {
		return err
	}
	if hc.Status.Version == "" || hc.Status.Endpoint == "" {
		return fmt.Errorf("the control plane is %w", errNotYet)
	}
	return r.applyPool(ctx, params)
}

func (r *poolRun) pauseDeployment(ctx context.Context) error {
	if r.md == nil {
		return nil
	}
	return r.Patch(ctx, r.md.DeepCopy(), client.RawPatch("application/merge-patch+json", []byte(`{"spec":{"paused":true}}`)), client.FieldOwner(v1.FieldOwner))
}

// remove deletes the MachineDeployment, waits for its nodes, then removes the templates.
func (r *poolRun) remove(ctx context.Context) (bool, error) {
	p := r.pool
	if !controllerutil.ContainsFinalizer(p, v1.Finalizer) {
		return true, nil
	}
	if _, err := deleteAndCheck(ctx, r.Client, newObject(gvkMachineHealthCheck, p.Namespace, p.Name)); err != nil {
		return false, err
	}
	gone, err := deleteAndCheck(ctx, r.Client, newObject(gvkMachineDeployment, p.Namespace, p.Name))
	if err != nil || !gone {
		return false, err
	}
	machines, err := r.machines(ctx)
	if err != nil || len(machines) > 0 {
		return false, err
	}
	if err := r.collectTemplates(ctx, nil); err != nil {
		return false, err
	}
	old := p.DeepCopy()
	controllerutil.RemoveFinalizer(p, v1.Finalizer)
	r.event(corev1.EventTypeNormal, "Deleted", "Delete", "The pool %s and its nodes are gone", p.Name)
	return true, client.IgnoreNotFound(r.Patch(ctx, p, client.MergeFrom(old)))
}
