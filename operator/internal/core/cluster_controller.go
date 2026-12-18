package core

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

const (
	// soon is the pace while something is on its way, settled the pace of a cluster where nothing happens.
	soon    = 10 * time.Second
	settled = 2 * time.Minute
)

// ClusterReconciler turns HostedClusters into clusters.
type ClusterReconciler struct {
	client.Client
	Options Options
	Events  events.EventRecorder
	// Logs reads the answer of the check that ends a restore.
	Logs LogReader
	// Resolve finds the addresses of a cluster's identity provider. Nil: the name service of this process.
	Resolve Resolver

	clients hostedClients
	addons  addonMemory
	issuers issuerMemory
}

func (r *ClusterReconciler) setup(mgr ctrl.Manager) error {
	all := handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, _ client.Object) []reconcile.Request {
		l := &v1.HostedClusterList{}
		if err := r.List(ctx, l); err != nil {
			log.FromContext(ctx).Error(err, "list the HostedClusters after a change of the settings")
			return nil
		}
		var out []reconcile.Request
		for _, hc := range l.Items {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKey{Name: hc.Name}})
		}
		return out
	})
	poolOf := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
		p, ok := o.(*v1.NodePool)
		if !ok || p.Namespace != v1.ControlPlaneNamespace(p.Spec.ClusterName) {
			return nil
		}
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: p.Spec.ClusterName}}}
	})
	c, err := ctrl.NewControllerManagedBy(mgr).Named("hostedcluster").
		WithOptions(controller.Options{MaxConcurrentReconciles: r.Options.Concurrency}).
		For(&v1.HostedCluster{}).
		Watches(&v1.NodePool{}, poolOf).
		Watches(&v1.CloisterConfig{}, all).
		Watches(&appsv1.StatefulSet{}, toCluster()).
		Watches(&batchv1.Job{}, toCluster()).
		Watches(&corev1.Namespace{}, toCluster()).
		Build(r)
	if err != nil {
		return err
	}
	return mgr.Add(&lateWatches{cache: mgr.GetCache(), client: mgr.GetClient(), controller: c, handler: toCluster(),
		kinds: lateKinds(gvkTenantControlPlane, gvkCluster, gvkMachine)})
}

// clusterRun is one look at one cluster.
type clusterRun struct {
	*ClusterReconciler
	hc    *v1.HostedCluster
	cfg   *v1.CloisterConfig
	pools []v1.NodePool

	endpoint       *endpoint
	cp             controlPlaneState
	publishedPorts []int32
	// waiting: come back soon.
	waiting bool
	// news are the Events of this round. They go out once the status is stored: a round that lost against another
	// change is done again, and would tell everything twice.
	news []func()
	// remark is a wish that cannot be fulfilled on a cluster that otherwise runs.
	remark string
}

func (r *clusterRun) cpNS() string                { return v1.ControlPlaneNamespace(r.hc.Name) }
func (r *clusterRun) nodesNS() string             { return v1.NodesNamespace(r.hc.Name) }
func (r *clusterRun) platform() v1.PlatformStatus { return r.cfg.Status.Platform }

func (r *clusterRun) event(kind, reason, action, format string, args ...any) {
	r.news = append(r.news, func() { r.Events.Eventf(r.hc, nil, kind, reason, action, format, args...) })
}

func (r *clusterRun) tell() {
	for _, say := range r.news {
		say()
	}
	r.news = nil
}

func (r *clusterRun) hasSharedKernelPool() bool {
	for _, p := range r.pools {
		if p.Spec.Provider == v1.ProviderPod {
			return r.hc.Spec.Isolation.AllowSharedKernel
		}
	}
	return false
}

// version is the one the control plane should run now. A wish that breaks the rules leaves it where it is.
func (r *clusterRun) version() string {
	if r.hc.Status.Version != "" && ValidateUpgrade(r.hc.Status.Version, r.hc.Spec.KubernetesVersion) != nil {
		return r.hc.Status.Version
	}
	return r.hc.Spec.KubernetesVersion
}

// Reconcile takes one HostedCluster a step further.
func (r *ClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	hc := &v1.HostedCluster{}
	if err := r.Get(ctx, req.NamespacedName, hc); err != nil {
		if absent(err) {
			r.clients.forget(req.Name)
			r.addons.forget(req.Name)
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	cfg, err := loadConfig(ctx, r.Client)
	if err != nil {
		return ctrl.Result{}, err
	}
	run := &clusterRun{ClusterReconciler: r, hc: hc, cfg: cfg}
	if run.pools, err = poolsOf(ctx, r.Client, hc.Name); err != nil {
		return ctrl.Result{}, err
	}
	if hc.DeletionTimestamp.IsZero() && !controllerutil.ContainsFinalizer(hc, v1.Finalizer) {
		old := hc.DeepCopy()
		controllerutil.AddFinalizer(hc, v1.Finalizer)
		if err := r.Patch(ctx, hc, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{})); err != nil {
			return ctrl.Result{}, err
		}
	}

	before := hc.DeepCopy()
	var stepErr error
	if hc.DeletionTimestamp.IsZero() {
		stepErr = run.steps(ctx)
	} else {
		done, err := run.remove(ctx)
		if done && err == nil {
			run.tell()
			return ctrl.Result{}, nil
		}
		stepErr, run.waiting = err, true
	}
	run.finishStatus(before, stepErr)
	if !reflect.DeepEqual(before.Status, hc.Status) {
		if err := r.Status().Update(ctx, hc); err != nil {
			return retryConflict(err)
		}
	}
	run.tell()
	switch {
	case stepErr != nil && !isSpecError(stepErr):
		return ctrl.Result{}, stepErr
	case run.waiting:
		return ctrl.Result{RequeueAfter: soon}, nil
	}
	return ctrl.Result{RequeueAfter: settled}, nil
}

// steps brings the cluster towards its spec. Each step sets its condition; one that cannot go on ends the round.
func (r *clusterRun) steps(ctx context.Context) error {
	hc := r.hc
	hc.Status.ControlPlaneNamespace, hc.Status.NodesNamespace = r.cpNS(), r.nodesNS()
	// Before the pause: a restore that has begun must not leave the cluster stopped.
	if held, err := r.restore(ctx); held || err != nil {
		return err
	}
	if hc.Spec.Paused && !r.restarting() {
		return r.pause(ctx)
	}
	if missing := engineMissing(r.cfg.Status.Engine); len(missing) > 0 || len(r.cfg.Status.Engine) == 0 {
		r.waiting = true
		r.condition(v1.ConditionEngineReady, false, "Missing", "The engine does not run completely. See CloisterConfig: %v", missing)
		return nil
	}
	r.condition(v1.ConditionEngineReady, true, "Running", "Cluster API, Kamaji and cert-manager run")

	if err := ValidateCluster(hc, r.platform()); err != nil {
		r.condition(v1.ConditionVersionSupported, ValidateUpgrade(hc.Status.Version, hc.Spec.KubernetesVersion) == nil, "Checked", "%s", err)
		// A running cluster goes on as it is: only a new one stops here.
		if hc.Status.Version == "" {
			return &specError{Field: "spec", Text: err.Error()}
		}
		r.remark = err.Error()
	} else {
		r.condition(v1.ConditionVersionSupported, true, "Supported", "Kubernetes %s is supported", hc.Spec.KubernetesVersion)
	}

	if err := r.applyNamespaces(ctx); err != nil {
		r.condition(v1.ConditionNamespaceReady, false, "NotApplied", "%s", err)
		return err
	}
	r.condition(v1.ConditionNamespaceReady, true, "Applied", "The namespaces %s and %s are ready", r.cpNS(), r.nodesNS())

	tcp, err := r.getControlPlane(ctx)
	if err != nil {
		return err
	}
	r.cp = readControlPlane(tcp)
	var endpointErr error
	if r.endpoint, endpointErr = r.resolveEndpoint(ctx, tcp); endpointErr != nil && (r.endpoint == nil || !isSpecError(endpointErr)) {
		r.condition(v1.ConditionEndpointReady, false, "NoEndpoint", "%s", endpointErr)
		return endpointErr
	}
	if r.publishedPorts, err = r.currentNodePorts(ctx); err != nil {
		return err
	}
	if err := r.applyPolicies(ctx); err != nil {
		return err
	}
	r.isolationCondition()
	if err := r.applyAccess(ctx); err != nil {
		return err
	}

	etcdReady, err := r.applyEtcd(ctx)
	if err != nil {
		r.condition(v1.ConditionEtcdReady, false, "NotApplied", "%s", err)
		return err
	}
	if !etcdReady {
		r.waiting = true
		r.condition(v1.ConditionEtcdReady, false, "Starting", "%s", readyText(hc.Status.Etcd.Ready, hc.Status.Etcd.Desired, "etcd member", "etcd members"))
		if tcp == nil || r.restarting() {
			// Kamaji would only fail and back off without it.
			return nil
		}
	} else {
		r.condition(v1.ConditionEtcdReady, true, "Ready", "%s", readyText(hc.Status.Etcd.Ready, hc.Status.Etcd.Desired, "etcd member", "etcd members"))
	}
	if err := r.applySnapshots(ctx); err != nil {
		return err
	}
	if err := r.applyControlPlane(ctx); err != nil {
		r.condition(v1.ConditionControlPlaneReady, false, "NotApplied", "%s", err)
		return err
	}
	r.recordVersion()
	if err := r.reportCertificates(ctx); err != nil {
		return err
	}
	if !r.controlPlaneConditions(endpointErr) {
		r.waiting = true
		return endpointErr
	}
	if err := r.applyClusterAPI(ctx); err != nil {
		if errors.Is(err, errNotYet) {
			r.waiting = true
			return nil
		}
		return err
	}
	if err := r.workInside(ctx); err != nil {
		return err
	}
	if err := r.finishRestore(ctx); err != nil {
		return err
	}
	r.nodesCondition()
	return endpointErr
}

// pause stops Cluster API too: otherwise it would go on replacing nodes.
func (r *clusterRun) pause(ctx context.Context) error {
	u := newObject(gvkCluster, r.cpNS(), r.hc.Name)
	err := r.Get(ctx, client.ObjectKeyFromObject(u), u)
	if absent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return r.Patch(ctx, u, client.RawPatch("application/merge-patch+json", []byte(`{"spec":{"paused":true}}`)), client.FieldOwner(v1.FieldOwner))
}

// poolsOf lists the pools of a cluster.
func poolsOf(ctx context.Context, c client.Client, cluster string) ([]v1.NodePool, error) {
	l := &v1.NodePoolList{}
	if err := c.List(ctx, l, client.InNamespace(v1.ControlPlaneNamespace(cluster))); err != nil {
		return nil, fmt.Errorf("list the pools of %s: %w", cluster, err)
	}
	return l.Items, nil
}
