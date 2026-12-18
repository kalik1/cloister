package hoststate

import (
	"strings"
	"testing"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Who may have a host that ran a node, step by step.
func TestApprovalAfterARelease(t *testing.T) {
	demo := v1alpha1.HostClaim{Cluster: "demo", Namespace: "cloister-demo", Machine: "m1"}
	other := v1alpha1.HostClaim{Cluster: "other", Namespace: "cloister-other", Machine: "m9"}
	// A cluster of the same name somewhere else is another cluster.
	twin := v1alpha1.HostClaim{Cluster: "demo", Namespace: "cloister-twin", Machine: "m1"}
	ran := func(claim v1alpha1.HostClaim, approved bool) *v1alpha1.Host {
		h := host(0, approved)
		Claim(h, claim)
		Installing(h, "sda")
		Written(h)
		return h
	}
	released := func(approved bool) *v1alpha1.Host {
		h := ran(demo, approved)
		Suspend(h)
		Release(h)
		return h
	}
	for name, c := range map[string]struct {
		host                 *v1alpha1.Host
		do                   func(*v1alpha1.Host) bool
		changed              bool
		erase, same, another bool
	}{
		"in use, approved":                      {ran(demo, true), nil, false, true, true, true},
		"released":                              {ran(demo, true), Suspend, true, true, true, false},
		"released, nobody had approved it":      {ran(demo, false), Suspend, false, false, false, false},
		"released before it got anything":       {func() *v1alpha1.Host { h := host(0, true); Claim(h, demo); return h }(), Suspend, false, true, true, true},
		"released a second time":                {released(true), func(h *v1alpha1.Host) bool { Claim(h, demo); Installing(h, "sda"); return Suspend(h) }, false, true, true, false},
		"released by another cluster later on":  {released(true), func(h *v1alpha1.Host) bool { Claim(h, other); Installing(h, "sda"); return Suspend(h) }, true, false, false, false},
		"comes back with its own word":          {released(true), Doubt, false, true, true, false},
		"approved again, then comes back":       {released(true), func(h *v1alpha1.Host) bool { h.Spec.Approved = true; Settle(h); return Doubt(h) }, true, false, false, false},
		"a clean host comes back":               {host(0, true), Doubt, false, true, true, true},
		"comes back while in use":               {ran(demo, true), Doubt, false, true, true, true},
		"comes back over the network":           {released(true), Withdraw, true, false, false, false},
		"started by Cloister":                   {released(true), Restore, true, true, true, true},
		"started by Cloister, was not approved": {released(false), Restore, false, false, false, false},
		"approved again by a person":            {released(true), func(h *v1alpha1.Host) bool { h.Spec.Approved = true; return Settle(h) }, true, true, true, true},
		"nothing to settle":                     {released(true), Settle, false, true, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := c.host
			if c.do != nil {
				if changed := c.do(h); changed != c.changed {
					t.Errorf("changed %v, want %v", changed, c.changed)
				}
			}
			if MayErase(h) != c.erase || MayServe(h, ClusterKey(demo)) != c.same || MayServe(h, ClusterKey(other)) != c.another {
				t.Errorf("erase %v, its cluster %v, another %v; approved %v, kept for %q",
					MayErase(h), MayServe(h, ClusterKey(demo)), MayServe(h, ClusterKey(other)), h.Spec.Approved, h.Annotations[AnnotationApprovedFor])
			}
			if MayServe(h, ClusterKey(twin)) != c.another || MayServe(h, "") != c.another {
				t.Error("a cluster with the same name elsewhere, or no name at all, counts as another cluster")
			}
			if h.Spec.Approved && h.Annotations[AnnotationApprovedFor] != "" && c.do != nil {
				t.Error("an approved host still carries what the release left")
			}
		})
	}
}

// What people read on a host that ran a node says what to check before they approve it.
func TestMessagesAfterARelease(t *testing.T) {
	no := false
	demo := v1alpha1.HostClaim{Cluster: "demo", Namespace: "cloister-demo", Machine: "m1"}
	for name, c := range map[string]struct {
		approved bool
		change   func(*v1alpha1.Host)
		phase    v1alpha1.HostPhase
		says     string
	}{
		"old node, nobody approved": {false, nil, v1alpha1.HostReleasing, "nothing is erased before somebody approves"},
		"old node, erasing":         {true, nil, v1alpha1.HostReleasing, "Erasing the old node"},
		"erased":                    {true, Wiped, v1alpha1.HostAvailable, "Ready for cloister-demo/demo only"},
		"old node kept":             {false, func(h *v1alpha1.Host) { h.Spec.WipeOnRelease = &no }, v1alpha1.HostDiscovered, "wipeOnRelease is false"},
	} {
		t.Run(name, func(t *testing.T) {
			h := host(0, c.approved)
			Claim(h, demo)
			Installing(h, "sda")
			Suspend(h)
			Release(h)
			if c.change != nil {
				c.change(h)
			}
			SetPhase(h, now)
			if h.Status.Phase != c.phase || !strings.Contains(h.Status.Message, c.says) {
				t.Errorf("%s: %s", h.Status.Phase, h.Status.Message)
			}
			if !h.Spec.Approved && c.says != "Erasing the old node" && !strings.Contains(h.Status.Message, "Power the machine off, start it from a Cloister boot media") {
				t.Errorf("the message does not say what to check: %s", h.Status.Message)
			}
		})
	}
}
