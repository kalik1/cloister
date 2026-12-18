package core

import (
	"net/netip"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
)

// reaches says whether an address is let through by one of the peers of a network policy.
func reaches(t *testing.T, peers []networkingv1.NetworkPolicyPeer, address string) bool {
	t.Helper()
	a := netip.MustParseAddr(address)
	for _, p := range peers {
		if p.IPBlock == nil || !netip.MustParsePrefix(p.IPBlock.CIDR).Contains(a) {
			continue
		}
		open := true
		for _, e := range p.IPBlock.Except {
			hole := netip.MustParsePrefix(e)
			if !netip.MustParsePrefix(p.IPBlock.CIDR).Contains(hole.Addr()) {
				t.Errorf("%s is not inside %s: the API server refuses such a policy", e, p.IPBlock.CIDR)
			}
			if hole.Contains(a) {
				open = false
			}
		}
		if open {
			return true
		}
	}
	return false
}

// The nodes run what the users of a hosted cluster bring. Whatever the cluster's spec allows, they must not reach
// this cluster's own networks or the link-local addresses, where a cloud's metadata service answers. The spec is not
// to be trusted for that: validation only remarks on a cluster that runs.
func TestAllowedNetworksNeverOpenThisCluster(t *testing.T) {
	management := []string{"10.96.0.0/16", "10.100.0.0/18", "192.168.6.200/32"}
	closed := []string{"10.96.0.1", "10.96.200.7", "10.100.3.5", "10.100.63.254", "192.168.6.200", "169.254.169.254", "169.254.0.1"}
	for name, c := range map[string]struct {
		blocked, allowed []string
		open             []string
	}{
		"nothing allowed":                     {open: []string{"1.1.1.1", "10.20.0.1"}},
		"a part of this cluster's network":    {allowed: []string{"10.100.3.0/24"}, open: []string{"1.1.1.1"}},
		"all of one of them":                  {allowed: []string{"10.96.0.0/16"}},
		"one address of it":                   {allowed: []string{"10.96.0.1"}},
		"the node itself":                     {blocked: []string{"192.168.0.0/16"}, allowed: []string{"192.168.6.200"}},
		"the metadata service":                {allowed: []string{"169.254.169.254/32"}},
		"all link-local addresses":            {allowed: []string{"169.254.0.0/16"}},
		"a network around this cluster's":     {blocked: []string{"10.0.0.0/8"}, allowed: []string{"10.0.0.0/8"}, open: []string{"10.1.2.3", "10.100.64.1"}},
		"the lab network around the node":     {blocked: []string{"192.168.0.0/16"}, allowed: []string{"192.168.6.0/24"}, open: []string{"192.168.6.7"}},
		"an exception that is fine, and more": {blocked: []string{"10.0.0.0/8"}, allowed: []string{"10.20.0.0/16", "10.100.3.0/24", "169.254.169.254"}, open: []string{"10.20.4.4"}},
		"everything":                          {allowed: []string{"0.0.0.0/0"}, open: []string{"8.8.8.8"}},
	} {
		t.Run(name, func(t *testing.T) {
			in := policyInput{Cluster: "demo", Management: management}
			in.Spec.Isolation.BlockedCIDRs, in.Spec.Isolation.AllowedCIDRs = c.blocked, c.allowed
			peers := outside(in)
			for _, a := range closed {
				if reaches(t, peers, a) {
					t.Errorf("the nodes reach %s", a)
				}
			}
			for _, a := range c.open {
				if !reaches(t, peers, a) {
					t.Errorf("the nodes do not reach %s, which the spec allows", a)
				}
			}
		})
	}
}
