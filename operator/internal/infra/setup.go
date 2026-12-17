package infra

import (
	"context"
	"errors"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Options of the infrastructure controllers.
type Options struct {
	// Drivers by name: vm, pod, metal. A CloisterMachine of a driver that is not here says so and waits.
	Drivers map[string]Driver
	// Concurrency is how many machines are worked on at the same time. 0: 5.
	Concurrency int
}

// SetupWithManager adds the CloisterCluster, CloisterControlPlane and CloisterMachine controllers. The manager's
// scheme must know infrastructure.cloister.magesgate.com and core/v1.
func SetupWithManager(mgr ctrl.Manager, o Options) error {
	if len(o.Drivers) == 0 {
		return errors.New("the infrastructure controllers need at least one driver")
	}
	if o.Concurrency == 0 {
		o.Concurrency = 5
	}
	if err := (&clusterReconciler{Client: mgr.GetClient()}).setup(mgr); err != nil {
		return fmt.Errorf("CloisterCluster controller: %w", err)
	}
	if err := (&controlPlaneReconciler{Client: mgr.GetClient()}).setup(mgr); err != nil {
		return fmt.Errorf("CloisterControlPlane controller: %w", err)
	}
	r := &machineReconciler{Client: mgr.GetClient(), live: mgr.GetAPIReader(), drivers: o.Drivers}
	if err := r.setup(mgr, o.Concurrency); err != nil {
		return fmt.Errorf("CloisterMachine controller: %w", err)
	}
	return nil
}

func (r *clusterReconciler) setup(mgr ctrl.Manager) error {
	c, err := ctrl.NewControllerManagedBy(mgr).Named("cloistercluster").For(&infrav1.CloisterCluster{}).Build(r)
	if err != nil {
		return err
	}
	return watchLate(mgr, c, map[client.Object]handler.MapFunc{newObject(kindCluster, "", ""): sameName})
}

func (r *controlPlaneReconciler) setup(mgr ctrl.Manager) error {
	c, err := ctrl.NewControllerManagedBy(mgr).Named("cloistercontrolplane").For(&infrav1.CloisterControlPlane{}).Build(r)
	if err != nil {
		return err
	}
	return watchLate(mgr, c, map[client.Object]handler.MapFunc{
		newObject(kindCluster, "", ""):            sameName,
		newObject(kindTenantControlPlane, "", ""): fromTenantControlPlane,
	})
}

func (r *machineReconciler) setup(mgr ctrl.Manager, concurrency int) error {
	c, err := ctrl.NewControllerManagedBy(mgr).Named("cloistermachine").
		WithOptions(controller.Options{MaxConcurrentReconciles: concurrency}).
		For(&infrav1.CloisterMachine{}).
		// Only the metadata is cached: a pod's change wakes its machine, and the driver reads the pod itself.
		Watches(metadataOf(schema.GroupVersionKind{Version: "v1", Kind: "Pod"}), handler.EnqueueRequestsFromMapFunc(fromWorkload)).
		Build(r)
	if err != nil {
		return err
	}
	return watchLate(mgr, c, map[client.Object]handler.MapFunc{
		newObject(kindMachine, "", ""): fromMachine,
		newObject(kindCluster, "", ""): r.fromCluster,
		metadataOf(kindVMI):            fromWorkload,
	})
}

func metadataOf(gvk schema.GroupVersionKind) *metav1.PartialObjectMetadata {
	m := &metav1.PartialObjectMetadata{}
	m.SetGroupVersionKind(gvk)
	return m
}

// sameName wakes the object with the same namespace and name: a Cluster and its CloisterCluster.
func sameName(_ context.Context, o client.Object) []reconcile.Request {
	return []reconcile.Request{{NamespacedName: client.ObjectKeyFromObject(o)}}
}

func fromTenantControlPlane(_ context.Context, o client.Object) []reconcile.Request {
	cluster := o.GetLabels()[v1.LabelCluster]
	if cluster == "" || o.GetName() != tenantControlPlaneName(cluster) {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: o.GetNamespace(), Name: cluster}}}
}

// fromWorkload wakes the CloisterMachine of a node pod or VM, which lives in the other namespace of the cluster.
func fromWorkload(_ context.Context, o client.Object) []reconcile.Request {
	cluster, machine := o.GetLabels()[v1.LabelCluster], o.GetLabels()[v1.LabelMachine]
	if cluster == "" || machine == "" || o.GetNamespace() != v1.NodesNamespace(cluster) {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: v1.ControlPlaneNamespace(cluster), Name: machine}}}
}
