package core

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func testPolicies() map[string]*networkingv1.NetworkPolicy {
	out := map[string]*networkingv1.NetworkPolicy{}
	for _, p := range networkPolicies(policyInput{
		Cluster: "demo", Spec: testCluster().Spec, Management: []string{"10.96.0.0/16", "10.100.0.0/18", "192.0.2.10/32"},
		Endpoint:        &endpoint{Type: v1.EndpointNodePort, Address: "192.0.2.10", Port: 30443, KonnectivityPort: 30444},
		SystemNamespace: "cloister-system", KubernetesAPI: []apiPeer{{Addresses: []string{"10.96.0.1"}, Ports: []int32{443}}, {Addresses: []string{"192.0.2.10"}, Ports: []int32{6443}}},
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

// The API server calls the webhooks of the hosted cluster's people. What the rule for its identity provider opens,
// a webhook can reach too.
func TestIdentityProviderEgress(t *testing.T) {
	const mgmtService, mgmtPod, node, metadata, blocked, lan, world = "10.96.0.1", "10.100.3.4", "192.0.2.10", "169.254.169.254", "198.51.100.7", "198.51.100.200", "8.8.8.8"
	for name, c := range map[string]struct {
		issuer  string
		addrs   []string
		ingress string
		// reach are the addresses the API server may go to, on port.
		port    int32
		reach   []string
		traefik bool
	}{
		"a provider on the internet":            {"https://login.example", []string{world}, node, 443, []string{world}, false},
		"its name is not found":                 {"https://login.example", nil, node, 443, []string{world}, false},
		"a provider on its own port":            {"https://login.example:8443/realms/x", []string{world}, node, 8443, []string{world}, false},
		"a provider in this cluster's networks": {"https://login.example", []string{mgmtPod}, node, 443, []string{world, mgmtPod}, false},
		"a provider in a blocked network":       {"https://login.example", []string{blocked}, node, 443, []string{world, blocked}, false},
		"a provider behind this ingress":        {"https://login.example", []string{node}, node, 443, []string{world, node}, true},
		"behind the node, on another port":      {"https://login.example:30443", []string{node}, node, 30443, []string{world, node}, false},
		"no Traefik here":                       {"https://login.example", []string{node}, "", 443, []string{world, node}, false},
		"a name that points at the metadata":    {"https://login.example", []string{metadata}, node, 443, []string{world}, false},
		"an IPv6 address":                       {"https://login.example", []string{"2001:db8::1"}, node, 443, []string{world}, false},
	} {
		t.Run(name, func(t *testing.T) {
			spec := testCluster().Spec
			spec.ControlPlane.OIDC = &v1.OIDCSpec{IssuerURL: c.issuer}
			spec.Isolation.BlockedCIDRs = []string{"198.51.100.0/25"}
			in := policyInput{
				Cluster: "demo", Spec: spec, Management: []string{"10.96.0.0/16", "10.100.0.0/18", "192.0.2.10/32"}, Issuer: c.addrs, Ingress: c.ingress,
				Endpoint: &endpoint{Type: v1.EndpointNodePort, Address: node, Port: 30443, KonnectivityPort: 30444},
			}
			traefik := false
			for _, ip := range []string{mgmtService, mgmtPod, node, metadata, blocked, lan, world} {
				open := false
				for _, rule := range oidcEgress(in) {
					for _, to := range rule.To {
						if to.IPBlock == nil {
							traefik = traefik || rule.Ports[0].Port.StrVal == traefikHTTPS
							continue
						}
						if !onlyPorts(rule.Ports, c.port) {
							t.Errorf("a rule opens other ports than %d: %+v", c.port, rule.Ports)
						}
						open = open || allows(to.IPBlock, netip.MustParseAddr(ip))
					}
				}
				// What is neither this cluster's, nor link-local, nor blocked is open, as for the nodes.
				want := slices.Contains(c.reach, ip) || ip == lan
				if open != want {
					t.Errorf("%s: open %v, want %v", ip, open, want)
				}
			}
			if traefik != c.traefik {
				t.Errorf("Traefik's HTTPS port open: %v, want %v", traefik, c.traefik)
			}
		})
	}
}

func TestIssuerAddresses(t *testing.T) {
	hc := testCluster()
	hc.Spec.ControlPlane.OIDC = &v1.OIDCSpec{IssuerURL: "https://login.example/realms/x"}
	answer, fail := []string{"10.100.3.4", "10.100.3.3"}, error(nil)
	r := &ClusterReconciler{Resolve: func(_ context.Context, host string) ([]string, error) {
		if host != "login.example" {
			t.Errorf("asked for %q", host)
		}
		return answer, fail
	}}
	run := &clusterRun{ClusterReconciler: r, hc: hc}
	if got := run.issuerAddresses(t.Context()); !slices.Equal(got, []string{"10.100.3.3", "10.100.3.4"}) || run.remark != "" {
		t.Errorf("%v, %q", got, run.remark)
	}
	// The name service is silent: the way stays open, and the cluster says what is wrong.
	fail = errors.New("no such host")
	run = &clusterRun{ClusterReconciler: r, hc: hc}
	if got := run.issuerAddresses(t.Context()); len(got) != 2 || !strings.Contains(run.remark, "login.example") {
		t.Errorf("%v, %q", got, run.remark)
	}
	hc.Spec.ControlPlane.OIDC.IssuerURL = "https://192.0.2.77:8443"
	if got := run.issuerAddresses(t.Context()); !slices.Equal(got, []string{"192.0.2.77"}) {
		t.Errorf("%v", got)
	}
	hc.Spec.ControlPlane.OIDC = nil
	if got := run.issuerAddresses(t.Context()); got != nil {
		t.Errorf("%v", got)
	}
}
