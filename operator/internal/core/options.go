// Package core holds the controllers people meet: CloisterConfig, HostedCluster, NodePool and NodeProvider.
// They turn those objects into Kamaji control planes, an etcd of the cluster's own, Cluster API objects, network
// policies and add-ons, all by server-side apply.
package core

import (
	"fmt"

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
	return nil
}

// SetupWithManager adds the core controllers to the manager.
func SetupWithManager(mgr ctrl.Manager, o Options) error {
	if err := o.Validate(); err != nil {
		return err
	}
	events := mgr.GetEventRecorder("cloister")
	if err := (&ConfigReconciler{Client: mgr.GetClient(), Options: o}).setup(mgr); err != nil {
		return fmt.Errorf("CloisterConfig controller: %w", err)
	}
	if err := (&ProviderReconciler{Client: mgr.GetClient()}).setup(mgr); err != nil {
		return fmt.Errorf("NodeProvider controller: %w", err)
	}
	if err := (&ClusterReconciler{Client: mgr.GetClient(), Options: o, Events: events}).setup(mgr); err != nil {
		return fmt.Errorf("HostedCluster controller: %w", err)
	}
	if err := (&PoolReconciler{Client: mgr.GetClient(), Options: o, Events: events}).setup(mgr); err != nil {
		return fmt.Errorf("NodePool controller: %w", err)
	}
	return registerMetrics(mgr.GetClient())
}
