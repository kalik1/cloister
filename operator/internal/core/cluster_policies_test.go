package core

import (
	"net/netip"
	"slices"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func testPolicies() map[string]*networkingv1.NetworkPolicy {
	out := map[string]*networkingv1.NetworkPolicy{}
	for _, p := range networkPolicies(policyInput{
		Cluster: "demo", Spec: testCluster().Spec, Management: []string{"10.96.0.0/16", "10.100.0.0/18", "192.0.2.10/32"},
		Endpoint:        &endpoint{Type: v1.EndpointNodePort, Address: "192.0.2.10", Port: 30443, KonnectivityPort: 30444},
		SystemNamespace: "cloister-system", KubernetesAPI: []string{"192.0.2.10"},
	}) {
		out[p.Namespace+"/"+p.Name] = p
	}
	return out
}

func TestEverythingStartsClosed(t *testing.T) {
	for _, ns := range []string{"cloister-demo", "cloister-demo-nodes"} {
		p := testPolicies()[ns+"/cloister-default-deny"]
		if p == nil {
			t.Fatalf("%s has no policy that closes it", ns)
		}
		if len(p.Spec.PodSelector.MatchLabels)+len(p.Spec.PodSelector.MatchExpressions) > 0 || len(p.Spec.PolicyTypes) != 2 || len(p.Spec.Ingress)+len(p.Spec.Egress) > 0 {
			t.Errorf("%s: %+v", ns, p.Spec)
		}
	}
}

// The nodes run other people's programs: what their policies open must leave this cluster's networks out, but for
// the two ports of their own control plane.
func TestNodesCannotReachThisCluster(t *testing.T) {
	checked := 0
	for name, p := range testPolicies() {
		if p.Namespace != "cloister-demo-nodes" {
			continue
		}
		for _, rule := range p.Spec.Egress {
			if len(rule.To) == 0 {
				t.Errorf("%s lets the nodes reach everything", name)
			}
			if onlyPorts(rule.Ports, 30443, 30444) {
				continue
			}
			for _, to := range rule.To {
				if to.IPBlock == nil {
					continue
				}
				checked++
				for _, ip := range []string{"10.96.0.1", "10.100.3.4", "192.0.2.10", "169.254.169.254"} {
					if allows(to.IPBlock, netip.MustParseAddr(ip)) {
						t.Errorf("%s lets the nodes reach %s", name, ip)
					}
				}
			}
		}
	}
	if checked == 0 {
		t.Error("the nodes' way out was not found: this test looks at nothing")
	}
}

func onlyPorts(list []networkingv1.NetworkPolicyPort, allowed ...int32) bool {
	for _, p := range list {
		if p.Port == nil || p.EndPort != nil || !slices.Contains(allowed, p.Port.IntVal) {
			return false
		}
	}
	return len(list) > 0
}

func allows(b *networkingv1.IPBlock, ip netip.Addr) bool {
	return netip.MustParsePrefix(b.CIDR).Contains(ip) &&
		!slices.ContainsFunc(b.Except, func(e string) bool { return netip.MustParsePrefix(e).Contains(ip) })
}
