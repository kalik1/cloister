package infra

import (
	"context"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
)

// replaceAfter is the age a machine must have before it is replaced. It keeps a host that ends every new node at once
// from having machines made and deleted without a pause.
const replaceAfter = time.Minute

// What a lost node still holds is not worth waiting for: no kubelet is left to end its pods or to let go of volumes.
var skipGoodbye = []string{
	"machine.cluster.x-k8s.io/exclude-node-draining",
	"machine.cluster.x-k8s.io/exclude-wait-for-node-volume-detach",
}

// replace deletes the Machine of a lost node, and its MachineSet makes another one.
//
// The pool's MachineHealthCheck does not do this reliably: a person may turn it off, and it stops when too many nodes
// are unhealthy, which is right for nodes that may come back. One lost node of one is too many for it, and so is a
// drained host that had half of the pool.
func (r *machineReconciler) replace(ctx context.Context, obj *infrav1.CloisterMachine, owner *unstructured.Unstructured, reason, why string) (ctrl.Result, error) {
	say := func(what string) { setReady(&obj.Status.Conditions, obj.Generation, false, reason, why+". "+what) }
	if !hasMachineSet(owner) {
		// Deleting this one would only make a node less.
		say("No MachineSet owns its Machine: delete the Machine and make a new one")
		return ctrl.Result{RequeueAfter: settledInterval}, nil
	}
	say("The node is being replaced")
	if owner.GetDeletionTimestamp() != nil {
		return ctrl.Result{RequeueAfter: pendingInterval}, nil
	}
	if wait := replaceAfter - time.Since(owner.GetCreationTimestamp().Time); wait > 0 {
		return ctrl.Result{RequeueAfter: wait}, nil
	}
	next := owner.DeepCopy()
	annotations := next.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	for _, a := range skipGoodbye {
		annotations[a] = "true"
	}
	next.SetAnnotations(annotations)
	if err := r.Patch(ctx, next, client.MergeFrom(owner)); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(fmt.Errorf("prepare the Machine %s for its replacement: %w", owner.GetName(), err))
	}
	uid := owner.GetUID()
	if err := r.Delete(ctx, next, client.Preconditions{UID: &uid}); client.IgnoreNotFound(err) != nil {
		return ctrl.Result{}, fmt.Errorf("delete the Machine %s of a lost node: %w", owner.GetName(), err)
	}
	ctrl.LoggerFrom(ctx).Info("deleted the Machine of a lost node, its MachineSet makes a new one", "machine", owner.GetName(), "reason", reason)
	return ctrl.Result{RequeueAfter: pendingInterval}, nil
}

func hasMachineSet(machine *unstructured.Unstructured) bool {
	ref := metav1.GetControllerOf(machine)
	return ref != nil && ref.Kind == kindMachineSet.Kind && groupOf(ref.APIVersion) == kindMachineSet.Group
}
