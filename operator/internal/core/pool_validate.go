package core

import (
	"fmt"
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/infra"
)

// poolName leaves room for the suffixes of Machines, which become host names.
var poolName = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,38}[a-z0-9])?$`)

// ValidatePool checks a pool against its cluster and provider, and returns its parameters with the defaults in.
func ValidatePool(p *v1.NodePool, hc *v1.HostedCluster, provider *v1.NodeProvider) (map[string]any, error) {
	bad := func(field, format string, args ...any) (map[string]any, error) {
		return nil, &specError{Field: field, Text: fmt.Sprintf(format, args...)}
	}
	if !poolName.MatchString(p.Name) {
		return bad("metadata.name", "use at most 40 small letters, digits and dashes, starting with a letter")
	}
	shared := provider.Spec.Isolation.Level == v1.IsolationSharedKernel
	onPods := provider.Spec.Driver == v1.ProviderPod && provider.Spec.Type == v1.ProviderBuiltIn
	if (shared || onPods) && !hc.Spec.Isolation.AllowSharedKernel {
		return bad("provider", "the nodes of %s share this cluster's kernel, and the cluster does not allow it. Choose another provider, or set isolation.allowSharedKernel on the cluster", provider.Name)
	}
	if onPods && hc.Spec.Networking.CNI == v1.CNIFlannel {
		return bad("provider", "Flannel needs a kernel module that a pod cannot load. Nodes in pods work with Calico")
	}
	elsewhere := provider.Spec.Type == v1.ProviderClusterAPI || provider.Spec.Driver == v1.ProviderMetal
	if elsewhere && hc.Spec.Endpoint.Type == v1.EndpointPassthrough {
		return bad("provider", "with the endpoint type Passthrough, people reach the API server by name on port 443, but the nodes need the API server and Konnectivity on an address of their own: they get the control plane's Service, inside this cluster, which %s nodes cannot reach. The endpoint cannot change after the cluster is made: for these nodes, make a cluster with NodePort or LoadBalancer", provider.Name)
	}
	if provider.Spec.Type == v1.ProviderClusterAPI && provider.Spec.ClusterTemplate != nil && hc.Spec.InfrastructureProvider != provider.Name {
		return bad("provider", "%s needs a cluster made for it: set infrastructureProvider to %s when you create the cluster", provider.Name, provider.Name)
	}
	if v := p.Spec.KubernetesVersion; v != "" {
		if err := ValidateSkew(hc.Spec.KubernetesVersion, v); err != nil {
			return bad("kubernetesVersion", "%s", err)
		}
	}
	if err := checkNodeLabels(p.Spec.Labels); err != nil {
		return bad("labels", "%s", err)
	}
	for _, t := range p.Spec.Taints {
		if errs := validation.IsQualifiedName(t.Key); len(errs) > 0 {
			return bad("taints", "%q: %s", t.Key, errs[0])
		}
	}
	params, err := CheckParameters(provider.Spec.ParametersSchema, p.Spec.Parameters)
	if err != nil {
		return bad("parameters", "%s", err)
	}
	if err := checkRollout(p.Spec.Rollout); err != nil {
		return bad("rollout", "%s", err)
	}
	if err := checkAllowed(hc, provider, params); err != nil {
		return bad("parameters", "%s", err)
	}
	if a := p.Spec.Autoscaling; a != nil && a.Min == 0 && provider.Spec.Driver == v1.ProviderMetal {
		return bad("autoscaling.min", "the autoscaler cannot know how big the next physical machine will be: keep at least 1")
	}
	return params, nil
}

// checkRollout refuses numbers that are mistakes. A percentage of a large pool can still come out above the most
// that is made at once; it is then cut to it, since the pool's size changes by itself.
func checkRollout(r v1.RolloutSpec) error {
	for name, v := range map[string]*intstr.IntOrString{"maxSurge": r.MaxSurge, "maxUnavailable": r.MaxUnavailable} {
		if v == nil {
			continue
		}
		n, err := intstr.GetScaledValueFromIntOrPercent(v, 100, true)
		switch {
		case err != nil:
			return fmt.Errorf("%s %q is neither a number of nodes nor a percentage like 25%%", name, v.String())
		case n < 0:
			return fmt.Errorf("%s is %s: it cannot be less than 0", name, v.String())
		case v.Type == intstr.String && n > 100:
			return fmt.Errorf("%s is %s: a pool has no more than 100%% of its nodes", name, v.String())
		case v.Type == intstr.Int && name == "maxSurge" && n > maxRolloutSurge:
			return fmt.Errorf("maxSurge is %d: at most %d new nodes are made at once", n, maxRolloutSurge)
		}
	}
	if isZero(r.MaxSurge, 1) && isZero(r.MaxUnavailable, 0) {
		return fmt.Errorf("maxSurge and maxUnavailable are both 0: no node could ever be replaced")
	}
	return nil
}

// isZero says whether a number of nodes or a percentage is none at all; def is what a missing one means.
func isZero(v *intstr.IntOrString, def int) bool {
	if v == nil {
		return def == 0
	}
	n, err := intstr.GetScaledValueFromIntOrPercent(v, 100, true)
	return err == nil && n == 0
}

// checkAllowed refuses what the pool names of this cluster and its HostedCluster does not allow. The drivers check
// again when they make a node; here the person who makes the pool is told at once. A network is written back in full.
func checkAllowed(hc *v1.HostedCluster, provider *v1.NodeProvider, params map[string]any) error {
	if provider.Spec.Type != v1.ProviderBuiltIn {
		return nil
	}
	switch provider.Spec.Driver {
	case v1.ProviderVM:
		if name, _ := params["network"].(string); name != "" {
			full, err := infra.CheckNetwork(hc, name)
			if err != nil {
				return err
			}
			params["network"] = full
		}
	case v1.ProviderPod:
		if name, _ := params["runtimeClassName"].(string); name != "" {
			return infra.CheckRuntimeClass(hc, name)
		}
	}
	return nil
}

// checkNodeLabels refuses what the kubelet refuses: it would not start, and the node would never come.
func checkNodeLabels(labels map[string]string) error {
	for k, val := range labels {
		if errs := validation.IsQualifiedName(k); len(errs) > 0 {
			return fmt.Errorf("%q: %s", k, errs[0])
		}
		if errs := validation.IsValidLabelValue(val); len(errs) > 0 {
			return fmt.Errorf("the value of %s: %s", k, errs[0])
		}
		prefix, _, found := strings.Cut(k, "/")
		if !found {
			continue
		}
		reserved := prefix == "kubernetes.io" || strings.HasSuffix(prefix, ".kubernetes.io") || prefix == "k8s.io" || strings.HasSuffix(prefix, ".k8s.io")
		open := prefix == "kubelet.kubernetes.io" || strings.HasSuffix(prefix, ".kubelet.kubernetes.io") ||
			prefix == "node.kubernetes.io" || strings.HasSuffix(prefix, ".node.kubernetes.io")
		if reserved && !open {
			return fmt.Errorf("a node may not give itself the label %s. Use a prefix of your own, or node.kubernetes.io", k)
		}
	}
	return nil
}
