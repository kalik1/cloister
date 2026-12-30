// Package core holds the controllers people meet: CloisterConfig, HostedCluster, NodePool and NodeProvider.
// They turn those objects into Kamaji control planes, an etcd of the cluster's own, Cluster API objects, network
// policies and add-ons, all by server-side apply.
package core

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
)

// Options of the core controllers.
type Options struct {
	// Version of Cloister, shown in CloisterConfig.
	Version string
	// SystemNamespace is where Cloister runs.
	SystemNamespace string
	// ServiceAccount the controller runs as, in SystemNamespace. It is given its rights namespace by namespace.
	ServiceAccount string
	// HostedAPI is how the controller reaches hosted API servers.
	HostedAPI HostedAPIPath
	// Concurrency is how many clusters and pools are worked on at the same time.
	Concurrency int
	// Image is Cloister's own image. The Jobs of a restore run it to move a snapshot to the etcd members. Without it
	// a restore is refused.
	Image string
	// ImagePullPolicy and ImagePullSecrets of Image, as the controller itself has them. The secrets are in
	// SystemNamespace.
	ImagePullPolicy  corev1.PullPolicy
	ImagePullSecrets []string
	// HeadlampNamespace is where Headlamp runs: the hosted clusters with spec.access.listInHeadlamp are listed for it
	// in a ConfigMap there. Empty: no list is kept.
	HeadlampNamespace string
	// HeadlampClusterName is the name Headlamp gives this cluster (its -in-cluster-context-name). A hosted cluster of
	// that name is never listed: Headlamp would show it in place of this one.
	HeadlampClusterName string
	// HostedClustersOff: Cloister is its boot server and the list of hosts alone. Only the CloisterConfig is looked
	// after here, and neither the engine nor the kinds of hosted clusters need to be in the cluster.
	HostedClustersOff bool
}

// HostedAPIPath is the way to a hosted API server.
type HostedAPIPath string

const (
	// HostedAPIService goes through the Service of the control plane: the normal way, in the cluster.
	HostedAPIService HostedAPIPath = "service"
	// HostedAPIEndpoint goes through the published endpoint: for a controller that runs outside the cluster.
	HostedAPIEndpoint HostedAPIPath = "endpoint"
)

// Validate checks the options.
func (o *Options) Validate() error {
	if o.HostedAPI != HostedAPIService && o.HostedAPI != HostedAPIEndpoint {
		return fmt.Errorf("hosted API path %q is not known: use %q or %q", o.HostedAPI, HostedAPIService, HostedAPIEndpoint)
	}
	if o.Concurrency < 1 {
		return fmt.Errorf("concurrency is %d: it must be at least 1", o.Concurrency)
	}
	if o.SystemNamespace == "" || o.ServiceAccount == "" {
		return fmt.Errorf("the system namespace and the service account must be set")
	}
	if o.HeadlampNamespace != "" && o.HeadlampClusterName == "" {
		return fmt.Errorf("with a namespace of Headlamp, the name Headlamp gives this cluster must be set")
	}
	switch o.ImagePullPolicy {
	case "", corev1.PullAlways, corev1.PullIfNotPresent, corev1.PullNever:
	default:
		return fmt.Errorf("image pull policy %q is not known: use Always, IfNotPresent or Never", o.ImagePullPolicy)
	}
	return nil
}

// SetupWithManager adds the core controllers to the manager: without hosted clusters, the one of the CloisterConfig.
func SetupWithManager(mgr ctrl.Manager, o Options) error {
	if err := o.Validate(); err != nil {
		return err
	}
	if err := (&ConfigReconciler{Client: mgr.GetClient(), Options: o}).setup(mgr); err != nil {
		return fmt.Errorf("CloisterConfig controller: %w", err)
	}
	if o.HostedClustersOff {
		return nil
	}
	events := mgr.GetEventRecorder("cloister")
	logs, err := NewLogReader(mgr.GetConfig())
	if err != nil {
		return fmt.Errorf("prepare the reading of logs: %w", err)
	}
	if err := (&ProviderReconciler{Client: mgr.GetClient()}).setup(mgr); err != nil {
		return fmt.Errorf("NodeProvider controller: %w", err)
	}
	if err := (&ClusterReconciler{Client: mgr.GetClient(), Options: o, Events: events, Logs: logs}).setup(mgr); err != nil {
		return fmt.Errorf("HostedCluster controller: %w", err)
	}
	if err := (&PoolReconciler{Client: mgr.GetClient(), Reader: mgr.GetAPIReader(), Options: o, Events: events}).setup(mgr); err != nil {
		return fmt.Errorf("NodePool controller: %w", err)
	}
	return registerMetrics(mgr.GetClient())
}
