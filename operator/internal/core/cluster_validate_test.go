package core

import (
	"strings"
	"testing"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func TestValidateCluster(t *testing.T) {
	platform := v1.PlatformStatus{NodeAddress: "192.0.2.10", ManagementCIDRs: []string{"10.96.0.0/16", "10.100.0.0/18"}}
	if err := ValidateCluster(testCluster(), platform); err != nil {
		t.Fatalf("a plain cluster: %v", err)
	}
	for name, c := range map[string]struct {
		change func(*v1.HostedCluster)
		want   string
	}{
		"pods on this cluster's services": {func(h *v1.HostedCluster) { h.Spec.Networking.PodCIDR = "10.96.0.0/14" }, "overlap"},
		"pods and services the same":      {func(h *v1.HostedCluster) { h.Spec.Networking.ServiceCIDR = "10.244.0.0/16" }, "overlap"},
		"network too small":               {func(h *v1.HostedCluster) { h.Spec.Networking.PodCIDR = "10.244.0.0/24" }, "/22 or larger"},
		"opening this cluster's network":  {func(h *v1.HostedCluster) { h.Spec.Isolation.AllowedCIDRs = []string{"10.100.3.0/24"} }, "always blocked"},
		"opening all of it":               {func(h *v1.HostedCluster) { h.Spec.Isolation.AllowedCIDRs = []string{"10.96.0.0/16"} }, "always blocked"},
		"opening the metadata service":    {func(h *v1.HostedCluster) { h.Spec.Isolation.AllowedCIDRs = []string{"169.254.169.254"} }, "link-local"},
		"a pattern for networks":          {func(h *v1.HostedCluster) { h.Spec.Isolation.AllowedNetworks = []string{"lan/br0", "lan/*"} }, "isolation.allowedNetworks"},
		"managed flag": {func(h *v1.HostedCluster) {
			h.Spec.ControlPlane.APIServer.ExtraArgs = []string{"--etcd-servers=http://x"}
		}, "sets --etcd-servers itself"},
		"flag without value":          {func(h *v1.HostedCluster) { h.Spec.ControlPlane.Scheduler.ExtraArgs = []string{"v=2"} }, "--name=value"},
		"passthrough without Traefik": {func(h *v1.HostedCluster) { h.Spec.Endpoint.Type = v1.EndpointPassthrough }, "Traefik"},
		"port with a load balancer": {func(h *v1.HostedCluster) {
			h.Spec.Endpoint = v1.EndpointSpec{Type: v1.EndpointLoadBalancer, Port: 30000}
		}, "NodePort only"},
		"a node port that is none": {func(h *v1.HostedCluster) {
			h.Spec.Endpoint = v1.EndpointSpec{Type: v1.EndpointNodePort, Port: 6443}
		}, "between 30000 and 32767"},
		"a node port one too high": {func(h *v1.HostedCluster) {
			h.Spec.Endpoint = v1.EndpointSpec{Type: v1.EndpointNodePort, Port: 32768}
		}, "between 30000 and 32767"},
		"two minors at once": {func(h *v1.HostedCluster) { h.Status.Version, h.Spec.KubernetesVersion = "v1.35.1", "v1.37.0" }, "1.36"},
	} {
		hc := testCluster()
		c.change(hc)
		if err := ValidateCluster(hc, platform); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want it to say %q", name, err, c.want)
		}
	}
}

func TestPickPorts(t *testing.T) {
	first := func(int32) int32 { return 0 }
	got, err := pickPorts(0, map[int32]bool{30000: true}, first)
	if err != nil || got != [2]int32{30001, 30002} {
		t.Errorf("%v, %v", got, err)
	}
	if got, err = pickPorts(30000, map[int32]bool{}, first); err != nil || got != [2]int32{30000, 30001} {
		t.Errorf("%v, %v", got, err)
	}
	if _, err = pickPorts(30000, map[int32]bool{30000: true}, first); !isSpecError(err) {
		t.Errorf("a port in use: %v", err)
	}
	all := map[int32]bool{}
	for p := nodePortFirst; p <= nodePortLast; p++ {
		all[p] = true
	}
	if _, err = pickPorts(0, all, first); err == nil {
		t.Error("no free port, and no error")
	}
}
