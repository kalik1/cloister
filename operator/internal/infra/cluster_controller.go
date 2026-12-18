package infra

import (
	"context"
	"reflect"

	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
)

// clusterReconciler reports the cluster-wide infrastructure to Cluster API. Cloister's providers need none of their
// own: the namespaces, policies and the endpoint are the HostedCluster's, so a known endpoint is all there is.
type clusterReconciler struct {
	client.Client
}

func (r *clusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	obj := &infrav1.CloisterCluster{}
	if err := r.Get(ctx, req.NamespacedName, obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !obj.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	paused, err := isPaused(ctx, r.Client, obj, ownCluster(obj))
	if err != nil {
		return ctrl.Result{}, err
	}
	before := obj.DeepCopy()
	setPaused(&obj.Status.Conditions, obj.Generation, paused)
	if !paused {
		reportCluster(obj)
	}
	if reflect.DeepEqual(before.Status, obj.Status) {
		return ctrl.Result{}, nil
	}
	return ctrl.Result{}, r.Status().Patch(ctx, obj, client.MergeFrom(before))
}

func reportCluster(obj *infrav1.CloisterCluster) {
	if e := obj.Spec.ControlPlaneEndpoint; e == nil || e.Host == "" || e.Port == 0 {
		setReady(&obj.Status.Conditions, obj.Generation, false, "WaitingForEndpoint", "The API server has no address yet")
		return
	}
	// Once true it stays true: Cluster API takes it as the end of the first setup, not as health.
	obj.Status.Initialization.Provisioned = ptr.To(true)
	setReady(&obj.Status.Conditions, obj.Generation, true, "Provisioned", "The API server has an address")
}

// ownCluster is the Cluster API Cluster of a CloisterCluster or CloisterControlPlane: they have its name.
func ownCluster(obj client.Object) string {
	if name := obj.GetLabels()[capiClusterLabel]; name != "" {
		return name
	}
	return obj.GetName()
}

// isPaused says whether the object, or the Cluster API Cluster of that name, is paused.
func isPaused(ctx context.Context, c client.Reader, obj client.Object, name string) (bool, error) {
	if _, ok := obj.GetAnnotations()[capiPaused]; ok {
		return true, nil
	}
	if name == "" {
		return false, nil
	}
	cluster := newObject(kindCluster, "", "")
	if err := c.Get(ctx, client.ObjectKey{Namespace: obj.GetNamespace(), Name: name}, cluster); err != nil {
		if absent(err) {
			return false, nil
		}
		return false, err
	}
	return boolean(cluster, "spec", "paused"), nil
}
