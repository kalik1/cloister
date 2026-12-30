// Package metal turns physical machines into nodes: the controllers of Host and BootMedia, and the metal driver of
// the infrastructure provider. The boot server (bootserver) and the agent on the machines (agent) are programs of
// their own; hoststate holds the rules all of them follow.
package metal

import (
	"fmt"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Options of the bare-metal controllers.
type Options struct {
	// Namespace of the Hosts, BootMedia and the boot server. Empty: cloister-system.
	Namespace string
	// HostedClustersOff: there are no machines of hosted clusters to follow. A host that was taken for one stays as it
	// is until they are turned on again.
	HostedClustersOff bool
}

func (o *Options) complete() {
	if o.Namespace == "" {
		o.Namespace = v1alpha1.SystemNamespace
	}
}

// SetupWithManager adds the Host and BootMedia controllers. The manager's scheme must know cloister.magesgate.com,
// infrastructure.cloister.magesgate.com and core/v1.
func SetupWithManager(mgr ctrl.Manager, o Options) error {
	o.complete()
	if err := (&mediaReconciler{client: mgr.GetClient(), namespace: o.Namespace, now: time.Now}).setup(mgr); err != nil {
		return fmt.Errorf("BootMedia controller: %w", err)
	}
	h := &hostReconciler{
		client: mgr.GetClient(), live: mgr.GetAPIReader(), namespace: o.Namespace, now: time.Now, dial: dialRedfish,
		claimsRest: o.HostedClustersOff,
	}
	if err := h.setup(mgr); err != nil {
		return fmt.Errorf("Host controller: %w", err)
	}
	a := &approvalReconciler{client: mgr.GetClient(), live: mgr.GetAPIReader(), namespace: o.Namespace, now: time.Now}
	if err := a.setup(mgr); err != nil {
		return fmt.Errorf("NodeApproval controller: %w", err)
	}
	return nil
}
