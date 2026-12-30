package core

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// testDNS knows one name; "slow.example.com" is a server that does not answer.
func testDNS(_ context.Context, _, host string) ([]netip.Addr, error) {
	switch host {
	case "api.example.com":
		return []netip.Addr{netip.MustParseAddr("192.0.2.50"), netip.MustParseAddr("::ffff:192.0.2.51"), netip.MustParseAddr("2001:db8::50")}, nil
	case "slow.example.com":
		return nil, &net.DNSError{Err: "i/o timeout", Name: host, IsTimeout: true}
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func TestControlPlaneAddresses(t *testing.T) {
	for _, tc := range []struct {
		endpoint string
		want     []string
		fails    bool
	}{
		{"", nil, false},
		{"192.0.2.10:6443", []string{"192.0.2.10"}, false},
		{"192.0.2.10", []string{"192.0.2.10"}, false},
		{"[2001:db8::1]:6443", []string{"2001:db8::1"}, false},
		{"2001:db8::1", []string{"2001:db8::1"}, false},
		{"api.example.com:6443", []string{"192.0.2.50", "192.0.2.51", "2001:db8::50"}, false},
		{"api.example.com", []string{"192.0.2.50", "192.0.2.51", "2001:db8::50"}, false},
		// Only in /etc/hosts of the nodes: nothing to block, and no reason to stop.
		{"k4all.local:6443", nil, false},
		// A list without the address would open the way that was closed a minute ago.
		{"slow.example.com:6443", nil, true},
	} {
		got, err := controlPlaneAddresses(t.Context(), tc.endpoint, testDNS)
		if (err != nil) != tc.fails || !slices.Equal(got, tc.want) {
			t.Errorf("%q: %v, %v", tc.endpoint, got, err)
		}
	}
}

func TestManagementNetworksHoldTheControlPlaneEndpoint(t *testing.T) {
	config := func(text string) *corev1.ConfigMap {
		return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Name: "kubeadm-config"}, Data: map[string]string{"ClusterConfiguration": text}}
	}
	nodes := []corev1.Node{{
		Spec:   corev1.NodeSpec{PodCIDRs: []string{"10.244.0.0/24"}},
		Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: "192.168.1.11"}}},
	}}
	for _, tc := range []struct {
		name, kubeadm string
		more, want    []string
	}{
		{"an address that moves between the control-plane nodes", "controlPlaneEndpoint: 192.168.1.5:6443\nnetworking: {podSubnet: 10.244.0.0/16, serviceSubnet: 10.96.0.0/12}\n", nil,
			[]string{"10.96.0.0/12", "10.244.0.0/16", "192.168.1.5/32", "192.168.1.11/32"}},
		{"a name of a load balancer", "controlPlaneEndpoint: api.example.com:6443\n", nil,
			[]string{"10.244.0.0/24", "192.0.2.50/32", "192.0.2.51/32", "192.168.1.11/32", "2001:db8::50/128"}},
		{"no endpoint", "networking: {podSubnet: 10.244.0.0/16}\n", nil, []string{"10.244.0.0/16", "192.168.1.11/32"}},
		{"a second network of the hosts, from the settings", "controlPlaneEndpoint: 192.168.1.5\n", []string{"172.16.0.0/24"},
			[]string{"10.244.0.0/24", "172.16.0.0/24", "192.168.1.5/32", "192.168.1.11/32"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, config(tc.kubeadm))
			kubeadm, err := kubeadmCIDRs(t.Context(), c, testDNS)
			if err != nil {
				t.Fatal(err)
			}
			// As managementCIDRs joins them, without the kinds the test's API server does not know.
			all := slices.Concat(tc.more, kubeadm, nodes[0].Spec.PodCIDRs, []string{nodes[0].Status.Addresses[0].Address})
			got, bad := normalizeCIDRs(all)
			if len(bad) > 0 || !slices.Equal(got, tc.want) {
				t.Errorf("got %v, cannot read %v", got, bad)
			}
		})
	}
	if _, err := kubeadmCIDRs(t.Context(), testClient(t, config("controlPlaneEndpoint: slow.example.com:6443\n")), testDNS); err == nil || errors.Is(err, context.Canceled) {
		t.Errorf("DNS that does not answer must stop the round: %v", err)
	}
	if got, err := kubeadmCIDRs(t.Context(), testClient(t), testDNS); err != nil || got != nil {
		t.Errorf("without kubeadm: %v, %v", got, err)
	}
}

// Boot media and the certificate of the boot server hold the address: a control plane that joins later, with a name
// that sorts first, must not change it.
func TestNodeAddressStaysWhileItsNodeIsThere(t *testing.T) {
	node := func(name, ip string, controlPlane bool) corev1.Node {
		n := corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{}},
			Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{Type: corev1.NodeHostName, Address: name}, {Type: corev1.NodeInternalIP, Address: ip}}}}
		if controlPlane {
			n.Labels["node-role.kubernetes.io/control-plane"] = ""
		}
		return n
	}
	first, second, later, worker := node("kube-1", "192.168.1.11", true), node("kube-2", "192.168.1.12", true), node("control-3", "192.168.1.13", true), node("a", "192.168.1.20", false)
	for _, tc := range []struct {
		name, current string
		nodes         []corev1.Node
		want          string
	}{
		{"none yet: the first control plane by name", "", []corev1.Node{worker, second, first}, "192.168.1.11"},
		{"another control plane joined", "192.168.1.11", []corev1.Node{worker, second, first, later}, "192.168.1.11"},
		{"its node is gone", "192.168.1.11", []corev1.Node{worker, second}, "192.168.1.12"},
		{"a name from the settings, now away", "boot.example.com", []corev1.Node{worker, first}, "192.168.1.11"},
	} {
		if got := nodeAddress(tc.nodes, tc.current); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}
