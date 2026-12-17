package core

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// onlyNewOrGone ignores updates: a Node's status changes every few seconds.
func onlyNewOrGone() builder.WatchesOption {
	return builder.WithPredicates(predicate.Funcs{UpdateFunc: func(event.UpdateEvent) bool { return false }})
}

// toCluster wakes the HostedCluster an object belongs to, by its label. Labels and not owner references: garbage
// collection must not remove things in an order of its own.
func toCluster() handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
		name := o.GetLabels()[v1.LabelCluster]
		if name == "" {
			return nil
		}
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: name}}}
	})
}

// toPool wakes the NodePool an object belongs to.
func toPool() handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
		cluster, pool := o.GetLabels()[v1.LabelCluster], o.GetLabels()[v1.LabelPool]
		if cluster == "" || pool == "" {
			return nil
		}
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: v1.ControlPlaneNamespace(cluster), Name: pool}}}
	})
}
