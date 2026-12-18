package infra

import (
	"context"
	"fmt"
	"reflect"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
)

// controlPlaneReconciler mirrors Kamaji's TenantControlPlane for Cluster API. It changes nothing: the HostedCluster
// controller makes the TenantControlPlane.
type controlPlaneReconciler struct {
	client.Client
}

func tenantControlPlaneName(cluster string) string { return cluster + "-cp" }

func (r *controlPlaneReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	obj := &infrav1.CloisterControlPlane{}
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
		tcp := newObject(kindTenantControlPlane, "", "")
		err := r.Get(ctx, client.ObjectKey{Namespace: obj.Namespace, Name: tenantControlPlaneName(obj.Name)}, tcp)
		switch {
		case absent(err):
			tcp = nil
		case err != nil:
			return ctrl.Result{}, fmt.Errorf("read the TenantControlPlane: %w", err)
		}
		reportControlPlane(obj, tcp)
	}
	if reflect.DeepEqual(before.Status, obj.Status) {
		return ctrl.Result{}, nil
	}
	return ctrl.Result{}, r.Status().Patch(ctx, obj, client.MergeFrom(before))
}

// reportControlPlane writes the status Cluster API reads. tcp is nil while there is none.
func reportControlPlane(obj *infrav1.CloisterControlPlane, tcp *unstructured.Unstructured) {
	st := &obj.Status
	// No Machine runs it, and its nodes are not control-plane nodes: Cluster API must not look for either.
	st.ExternalManagedControlPlane = ptr.To(true)
	if tcp == nil {
		st.Replicas, st.ReadyReplicas, st.AvailableReplicas, st.UpToDateReplicas = ptr.To[int32](0), ptr.To[int32](0), ptr.To[int32](0), ptr.To[int32](0)
		setReady(&st.Conditions, obj.Generation, false, "WaitingForControlPlane", "Kamaji has not got this control plane yet")
		return
	}
	dep := []string{"status", "kubernetesResources", "deployment"}
	field := func(name string) *int32 { return ptr.To(num(tcp, append(dep[:len(dep):len(dep)], name)...)) }
	st.Replicas, st.ReadyReplicas = field("replicas"), field("readyReplicas")
	st.AvailableReplicas, st.UpToDateReplicas = field("availableReplicas"), field("updatedReplicas")
	st.Selector = str(tcp, append(dep, "selector")...)

	phase := str(tcp, "status", "kubernetesResources", "version", "status")
	if v := str(tcp, "status", "kubernetesResources", "version", "version"); v != "" {
		st.Version = v
	}
	if *st.ReadyReplicas == 0 {
		setReady(&st.Conditions, obj.Generation, false, "NotReady", fmt.Sprintf("No API server is ready. Kamaji says: %s", orUnknown(phase)))
		return
	}
	switch phase {
	case "Ready":
		// Once true it stays true, also while the control plane is down later: that is the contract.
		st.Initialization.ControlPlaneInitialized = ptr.To(true)
		setReady(&st.Conditions, obj.Generation, true, "Running", "The API server answers")
	case "Upgrading", "Migrating", "CertificateAuthorityRotating", "WriteLimited":
		setReady(&st.Conditions, obj.Generation, true, phase, "The API server answers while Kamaji works on it")
	default:
		setReady(&st.Conditions, obj.Generation, false, "NotReady", fmt.Sprintf("Kamaji says: %s", orUnknown(phase)))
	}
}

func orUnknown(s string) string {
	if s == "" {
		return "nothing yet"
	}
	return s
}
