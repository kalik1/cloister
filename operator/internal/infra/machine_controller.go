package infra

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/cloudconfig"
)

const (
	// pendingInterval is how often an unfinished machine is looked at, besides the watches.
	pendingInterval = 10 * time.Second
	// deletingInterval is the same for one on its way out.
	deletingInterval = 5 * time.Second
	// settledInterval refreshes the addresses of a running machine, in case an event was missed.
	settledInterval = 5 * time.Minute
)

// machineReconciler turns CloisterMachines into nodes through the drivers.
type machineReconciler struct {
	client.Client
	// live reads Secrets without a cache: a cache would need to list those of the whole cluster.
	live    client.Reader
	drivers map[string]Driver
}

func (r *machineReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	obj := &infrav1.CloisterMachine{}
	if err := r.Get(ctx, req.NamespacedName, obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	before := obj.DeepCopy()
	res, err := r.reconcile(ctx, obj)
	if !obj.DeletionTimestamp.IsZero() && !controllerutil.ContainsFinalizer(obj, v1.Finalizer) {
		return res, err // nothing is left to write to
	}
	if !reflect.DeepEqual(before.Status, obj.Status) {
		base := obj.DeepCopy()
		base.Status = before.Status
		if perr := r.Status().Patch(ctx, obj, client.MergeFrom(base)); client.IgnoreNotFound(perr) != nil {
			err = errors.Join(err, fmt.Errorf("write the status: %w", perr))
		}
	}
	return res, err
}

// reconcile works on obj and leaves its findings in obj.Status; only metadata and spec are written here.
func (r *machineReconciler) reconcile(ctx context.Context, obj *infrav1.CloisterMachine) (ctrl.Result, error) {
	owner, err := r.ownerMachine(ctx, obj)
	if err != nil {
		return ctrl.Result{}, err
	}
	// One name for the pause and for the readiness below. The label alone is not enough: a machine that has only its
	// owner yet would be worked on while its cluster is paused.
	cluster := machineCluster(obj, owner)
	paused, err := isPaused(ctx, r.Client, obj, cluster)
	if err != nil {
		return ctrl.Result{}, err
	}
	setPaused(&obj.Status.Conditions, obj.Generation, paused)
	if paused {
		return ctrl.Result{}, nil
	}
	wait := func(reason, message string) (ctrl.Result, error) {
		setReady(&obj.Status.Conditions, obj.Generation, false, reason, message)
		return ctrl.Result{}, nil
	}
	driver := r.drivers[obj.Spec.Driver]
	if driver == nil {
		return wait("DriverNotAvailable", "The driver "+obj.Spec.Driver+" is not turned on in this installation")
	}
	m, err := describe(obj, owner)
	if err != nil {
		if !obj.DeletionTimestamp.IsZero() {
			// No workload was ever made for an object like this.
			return ctrl.Result{}, r.dropFinalizer(ctx, obj)
		}
		return wait("Invalid", err.Error())
	}
	if !obj.DeletionTimestamp.IsZero() {
		return r.delete(ctx, obj, driver, m)
	}
	if owner == nil {
		return wait("WaitingForMachine", "Cluster API has not set the owner Machine yet")
	}
	if err := r.addFinalizer(ctx, obj); err != nil {
		return ctrl.Result{}, err
	}
	ready, err := r.infrastructureReady(ctx, obj.Namespace, cluster)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !ready {
		return wait("WaitingForCluster", "The cluster's API server has no address yet")
	}
	secret := str(owner, "spec", "bootstrap", "dataSecretName")
	if secret == "" {
		return wait("WaitingForBootstrapData", "Cluster API has not written the node's bootstrap data yet")
	}
	if reason, err := r.loadBootstrap(ctx, &m, secret); err != nil {
		return ctrl.Result{}, err
	} else if reason != "" {
		return wait("InvalidBootstrapData", reason)
	}
	return r.ensure(ctx, obj, owner, driver, m)
}

func (r *machineReconciler) ensure(ctx context.Context, obj *infrav1.CloisterMachine, owner *unstructured.Unstructured, driver Driver, m Machine) (ctrl.Result, error) {
	st, err := driver.Ensure(ctx, m)
	var invalid *invalidError
	if errors.As(err, &invalid) {
		setReady(&obj.Status.Conditions, obj.Generation, false, "Invalid", invalid.Error())
		return ctrl.Result{}, nil
	}
	if err != nil {
		setReady(&obj.Status.Conditions, obj.Generation, false, "Error", err.Error())
		return ctrl.Result{}, err
	}
	if st.Workload != "" {
		obj.Status.Workload = st.Workload
	}
	if len(st.Addresses) > 0 {
		obj.Status.Addresses = st.Addresses
	}
	if st.Provisioned {
		if err := r.setProviderID(ctx, obj, m.ProviderID()); err != nil {
			return ctrl.Result{}, err
		}
		// Once true it stays true: Cluster API takes it as the end of the first setup, not as health.
		obj.Status.Initialization.Provisioned = ptr.To(true)
		setReady(&obj.Status.Conditions, obj.Generation, true, "Running", st.Message)
		return ctrl.Result{RequeueAfter: orElse(st.RequeueAfter, settledInterval)}, nil
	}
	reason := st.Reason
	if reason == "" {
		reason = "Provisioning"
	}
	if st.Lost {
		return r.replace(ctx, obj, owner, reason, st.Message)
	}
	setReady(&obj.Status.Conditions, obj.Generation, false, reason, st.Message)
	if st.Failed {
		return ctrl.Result{RequeueAfter: settledInterval}, nil
	}
	return ctrl.Result{RequeueAfter: orElse(st.RequeueAfter, pendingInterval)}, nil
}

func (r *machineReconciler) delete(ctx context.Context, obj *infrav1.CloisterMachine, driver Driver, m Machine) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(obj, v1.Finalizer) {
		return ctrl.Result{}, nil
	}
	setReady(&obj.Status.Conditions, obj.Generation, false, "Deleting", "The node is being removed")
	done, err := driver.Delete(ctx, m)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("remove the node: %w", err)
	}
	if !done {
		return ctrl.Result{RequeueAfter: deletingInterval}, nil
	}
	return ctrl.Result{}, r.dropFinalizer(ctx, obj)
}

// describe collects what is known of the machine without its bootstrap data.
//
// The namespace must be the cluster's own control-plane namespace. The labels alone would let anybody who may make a
// CloisterMachine somewhere have pods and VMs made among another cluster's nodes.
func describe(obj *infrav1.CloisterMachine, owner *unstructured.Unstructured) (Machine, error) {
	m := Machine{Name: obj.Name, Parameters: obj.Spec.Parameters.Raw, Object: obj,
		Cluster: obj.Labels[v1.LabelCluster], Pool: obj.Labels[v1.LabelPool]}
	if owner != nil {
		if m.Cluster == "" {
			m.Cluster = str(owner, "spec", "clusterName")
		}
		if m.Pool == "" {
			m.Pool = owner.GetLabels()[v1.LabelPool]
		}
		m.KubernetesVersion = str(owner, "spec", "version")
	}
	if m.Cluster == "" {
		m.Cluster = obj.Labels[capiClusterLabel]
	}
	if m.Cluster == "" || obj.Namespace != v1.ControlPlaneNamespace(m.Cluster) {
		return m, fmt.Errorf("a machine of the cluster %q must be in the namespace %s, not in %s", m.Cluster, v1.ControlPlaneNamespace(m.Cluster), obj.Namespace)
	}
	m.NodesNamespace = v1.NodesNamespace(m.Cluster)
	return m, nil
}

// ownerMachine is the Cluster API Machine that owns obj, or nil.
func (r *machineReconciler) ownerMachine(ctx context.Context, obj *infrav1.CloisterMachine) (*unstructured.Unstructured, error) {
	for _, ref := range obj.OwnerReferences {
		if ref.Kind != kindMachine.Kind || groupOf(ref.APIVersion) != kindMachine.Group {
			continue
		}
		u := newObject(kindMachine, "", "")
		err := r.Get(ctx, client.ObjectKey{Namespace: obj.Namespace, Name: ref.Name}, u)
		if absent(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read the Machine %s: %w", ref.Name, err)
		}
		return u, nil
	}
	return nil, nil
}

// machineCluster is the name of the machine's Cluster API Cluster: Cluster API's label, what the owner Machine says,
// then Cloister's label. Empty when nothing says it yet.
func machineCluster(obj *infrav1.CloisterMachine, owner *unstructured.Unstructured) string {
	return cmp.Or(obj.Labels[capiClusterLabel], str(owner, "spec", "clusterName"), obj.Labels[v1.LabelCluster])
}

func (r *machineReconciler) infrastructureReady(ctx context.Context, namespace, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	cluster := newObject(kindCluster, "", "")
	if err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, cluster); err != nil {
		if absent(err) {
			return false, nil
		}
		return false, fmt.Errorf("read the Cluster %s: %w", name, err)
	}
	return boolean(cluster, "status", "initialization", "infrastructureProvisioned"), nil
}

// loadBootstrap reads the bootstrap data. A machine that runs already does without: Cluster API may have removed the
// Secret. The returned reason is a mistake in the data, for people.
func (r *machineReconciler) loadBootstrap(ctx context.Context, m *Machine, name string) (reason string, err error) {
	secret := &corev1.Secret{}
	err = r.live.Get(ctx, client.ObjectKey{Namespace: m.Object.Namespace, Name: name}, secret)
	if apierrors.IsNotFound(err) && ptr.Deref(m.Object.Status.Initialization.Provisioned, false) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the bootstrap data %s: %w", name, err)
	}
	if f := string(secret.Data["format"]); f != "" && f != "cloud-config" {
		return "The bootstrap data has the format " + f + ": set format cloud-config in the KubeadmConfigTemplate", nil
	}
	m.BootstrapRaw = secret.Data["value"]
	cfg, err := cloudconfig.Parse(m.BootstrapRaw)
	if err != nil {
		return err.Error(), nil
	}
	m.Bootstrap, m.SSHAuthorizedKeys = cfg, cfg.SSHAuthorizedKeys()
	return "", nil
}

// The three writes below leave obj.Status alone: a patch answers with the stored object, and the status found so far
// would be lost with it.

func (r *machineReconciler) addFinalizer(ctx context.Context, obj *infrav1.CloisterMachine) error {
	return r.patchObject(ctx, obj, func(o *infrav1.CloisterMachine) { controllerutil.AddFinalizer(o, v1.Finalizer) })
}

func (r *machineReconciler) dropFinalizer(ctx context.Context, obj *infrav1.CloisterMachine) error {
	return client.IgnoreNotFound(r.patchObject(ctx, obj, func(o *infrav1.CloisterMachine) { controllerutil.RemoveFinalizer(o, v1.Finalizer) }))
}

func (r *machineReconciler) setProviderID(ctx context.Context, obj *infrav1.CloisterMachine, id string) error {
	return r.patchObject(ctx, obj, func(o *infrav1.CloisterMachine) { o.Spec.ProviderID = id })
}

func (r *machineReconciler) patchObject(ctx context.Context, obj *infrav1.CloisterMachine, change func(*infrav1.CloisterMachine)) error {
	next := obj.DeepCopy()
	change(next)
	if reflect.DeepEqual(next, obj) {
		return nil
	}
	// The lock keeps two writers from dropping each other's finalizers: a merge patch replaces the whole list.
	if err := r.Patch(ctx, next, client.MergeFromWithOptions(obj, client.MergeFromWithOptimisticLock{})); err != nil {
		return fmt.Errorf("update the machine: %w", err)
	}
	obj.ObjectMeta, obj.Spec = next.ObjectMeta, next.Spec
	return nil
}

// fromMachine wakes the CloisterMachine of a Cluster API Machine.
func fromMachine(_ context.Context, o client.Object) []reconcile.Request {
	u, ok := o.(*unstructured.Unstructured)
	if !ok || str(u, "spec", "infrastructureRef", "apiGroup") != infrav1.GroupVersion.Group || str(u, "spec", "infrastructureRef", "kind") != "CloisterMachine" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: u.GetNamespace(), Name: str(u, "spec", "infrastructureRef", "name")}}}
}

// fromCluster wakes every machine of a cluster: it was unpaused, or its infrastructure is ready. A machine without
// Cluster API's label may be one of them, so it is woken too.
func (r *machineReconciler) fromCluster(ctx context.Context, o client.Object) []reconcile.Request {
	list := &infrav1.CloisterMachineList{}
	if err := r.List(ctx, list, client.InNamespace(o.GetNamespace())); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "cannot list the machines of a cluster", "cluster", client.ObjectKeyFromObject(o))
		return nil
	}
	var out []reconcile.Request
	for i := range list.Items {
		if of := list.Items[i].Labels[capiClusterLabel]; of == "" || of == o.GetName() {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
		}
	}
	return out
}

func orElse(d, other time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return other
}
