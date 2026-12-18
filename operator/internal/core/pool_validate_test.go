package core

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func rawJSON(s string) *runtime.RawExtension { return &runtime.RawExtension{Raw: []byte(s)} }

func TestValidatePool(t *testing.T) {
	for name, c := range map[string]struct {
		provider string
		change   func(*v1.NodePool, *v1.HostedCluster)
		want     string // empty: the pool is fine
	}{
		"virtual machines":  {v1.ProviderVM, func(*v1.NodePool, *v1.HostedCluster) {}, ""},
		"pods, not allowed": {v1.ProviderPod, func(*v1.NodePool, *v1.HostedCluster) {}, "allowSharedKernel"},
		"pods, allowed":     {v1.ProviderPod, func(_ *v1.NodePool, h *v1.HostedCluster) { h.Spec.Isolation.AllowSharedKernel = true }, ""},
		"pods with Flannel": {v1.ProviderPod, func(_ *v1.NodePool, h *v1.HostedCluster) {
			h.Spec.Isolation.AllowSharedKernel, h.Spec.Networking.CNI = true, v1.CNIFlannel
		}, "Flannel needs a kernel module"},
		"metal behind Passthrough": {v1.ProviderMetal, func(_ *v1.NodePool, h *v1.HostedCluster) { h.Spec.Endpoint.Type = v1.EndpointPassthrough }, "cannot reach"},
		"metal down to none":       {v1.ProviderMetal, func(p *v1.NodePool, _ *v1.HostedCluster) { p.Spec.Autoscaling = &v1.AutoscalingSpec{Max: 3} }, "at least 1"},
		"newer than the cluster":   {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) { p.Spec.KubernetesVersion = "v1.37.0" }, "kubernetesVersion"},
		"a label of Kubernetes": {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) {
			p.Spec.Labels = map[string]string{"node-role.kubernetes.io/x": ""}
		}, "may not give itself"},
		"allowed labels": {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) {
			p.Spec.Labels = map[string]string{"node.kubernetes.io/x": "", "disk": "fast"}
		}, ""},
		"a wrong parameter":        {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) { p.Spec.Parameters = rawJSON(`{"cores":0}`) }, "parameters.cores"},
		"an unknown parameter":     {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) { p.Spec.Parameters = rawJSON(`{"core":2}`) }, "core"},
		"a network nobody allowed": {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) { p.Spec.Parameters = rawJSON(`{"network":"lan/br0"}`) }, "isolation.allowedNetworks"},
		"another network than the allowed one": {v1.ProviderVM, func(p *v1.NodePool, h *v1.HostedCluster) {
			p.Spec.Parameters, h.Spec.Isolation.AllowedNetworks = rawJSON(`{"network":"storage/br0"}`), []string{"lan/br0"}
		}, "storage/br0"},
		"an allowed network": {v1.ProviderVM, func(p *v1.NodePool, h *v1.HostedCluster) {
			p.Spec.Parameters, h.Spec.Isolation.AllowedNetworks = rawJSON(`{"network":"lan/br0"}`), []string{"lan/br0"}
		}, ""},
		"a network of the nodes' namespace": {v1.ProviderVM, func(p *v1.NodePool, h *v1.HostedCluster) {
			p.Spec.Parameters, h.Spec.Isolation.AllowedNetworks = rawJSON(`{"network":"br0"}`), []string{"cloister-demo-nodes/br0"}
		}, ""},
		"two networks in one name": {v1.ProviderVM, func(p *v1.NodePool, h *v1.HostedCluster) {
			p.Spec.Parameters, h.Spec.Isolation.AllowedNetworks = rawJSON(`{"network":"lan/br0,storage/br0"}`), []string{"lan/br0"}
		}, "network"},
		"moving VMs need a network, so an allowed one": {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) {
			p.Spec.Parameters = rawJSON(`{"network":"lan/br0","evictionStrategy":"LiveMigrate"}`)
		}, "isolation.allowedNetworks"},
		"a runtime class nobody allowed": {v1.ProviderPod, func(p *v1.NodePool, h *v1.HostedCluster) {
			p.Spec.Parameters, h.Spec.Isolation.AllowSharedKernel = rawJSON(`{"runtimeClassName":"fast"}`), true
		}, "isolation.allowedRuntimeClasses"},
		"an allowed runtime class": {v1.ProviderPod, func(p *v1.NodePool, h *v1.HostedCluster) {
			p.Spec.Parameters, h.Spec.Isolation = rawJSON(`{"runtimeClassName":"fast"}`), v1.IsolationSpec{AllowSharedKernel: true, AllowedRuntimeClasses: []string{"fast"}}
		}, ""},
		"a surge of hundreds": {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) { p.Spec.Rollout.MaxSurge = ptrTo(intstr.FromInt32(1000)) }, "at most 50"},
		"a surge of 300%":     {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) { p.Spec.Rollout.MaxSurge = ptrTo(intstr.FromString("300%")) }, "100%"},
		"a surge of words":    {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) { p.Spec.Rollout.MaxSurge = ptrTo(intstr.FromString("many")) }, "neither a number"},
		"a negative surge":    {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) { p.Spec.Rollout.MaxSurge = ptrTo(intstr.FromInt32(-1)) }, "less than 0"},
		"no way to replace": {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) {
			p.Spec.Rollout.MaxSurge = ptrTo(intstr.FromInt32(0))
		}, "no node could ever be replaced"},
		"all at once": {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) {
			p.Spec.Rollout = v1.RolloutSpec{MaxSurge: ptrTo(intstr.FromString("100%")), MaxUnavailable: ptrTo(intstr.FromString("100%"))}
		}, ""},
		"in place": {v1.ProviderMetal, func(p *v1.NodePool, _ *v1.HostedCluster) {
			p.Spec.Rollout = v1.RolloutSpec{MaxSurge: ptrTo(intstr.FromInt32(0)), MaxUnavailable: ptrTo(intstr.FromInt32(1))}
		}, ""},
		"a name with a dot": {v1.ProviderVM, func(p *v1.NodePool, _ *v1.HostedCluster) { p.Name = "a.b" }, "metadata.name"},
	} {
		p, hc := testPool(c.provider), testCluster()
		c.change(p, hc)
		_, err := ValidatePool(p, hc, testProvider(t, c.provider))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.want != "" && (!isSpecError(err) || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want it to say %q", name, err, c.want)
		}
	}
}

// The template gets the network's full name: what was checked is what the driver reads.
func TestNetworkIsWrittenInFull(t *testing.T) {
	p, hc := testPool(v1.ProviderVM), testCluster()
	p.Spec.Parameters, hc.Spec.Isolation.AllowedNetworks = rawJSON(`{"network":"br0"}`), []string{"br0"}
	params, err := ValidatePool(p, hc, testProvider(t, v1.ProviderVM))
	if err != nil || params["network"] != "cloister-demo-nodes/br0" {
		t.Errorf("%v %v", params["network"], err)
	}
}

func TestParametersGetTheirDefaults(t *testing.T) {
	for _, name := range []string{v1.ProviderVM, v1.ProviderPod, v1.ProviderMetal} {
		if got, err := CheckParameters(testProvider(t, name).Spec.ParametersSchema, nil); err != nil || len(got) == 0 {
			t.Errorf("%s: its own defaults: %v, %v", name, got, err)
		}
	}
	got, err := CheckParameters(testProvider(t, v1.ProviderVM).Spec.ParametersSchema, rawJSON(`{"cores":8}`))
	if err != nil || got["cores"] != int64(8) || got["memory"] != "4Gi" {
		t.Errorf("%v, %v", got, err)
	}
}
