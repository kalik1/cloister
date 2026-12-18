package metal

import (
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// nodeNetwork is the fixed address of a host's node. When nobody named the network card for it, it is the card the
// machine reached Cloister with: on a machine with several cards, a profile for "any card" lands on whichever comes
// up first, and the node's address ends up in the wrong network. A host whose inventory does not say (it was taken
// by an agent older than this) keeps the profile for any card.
func nodeNetwork(h *v1alpha1.Host) *v1alpha1.HostNetwork {
	n := h.Spec.Network
	if n == nil || n.Interface != "" || h.Status.Inventory == nil {
		return n
	}
	for _, nic := range h.Status.Inventory.NICs {
		if nic.Uplink {
			with := *n
			// The MAC address, not the name: the installed system may name the card in another way.
			with.Interface = nic.MAC
			return &with
		}
	}
	return n
}
