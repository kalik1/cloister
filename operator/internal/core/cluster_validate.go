package core

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/infra"
)

// managedFlags of the API server come from the HostedCluster's own fields, or keep clusters apart: extraArgs must
// not change them.
var managedFlags = []string{
	"--etcd-servers", "--etcd-cafile", "--etcd-certfile", "--etcd-keyfile", "--etcd-prefix", "--secure-port", "--advertise-address",
	"--service-cluster-ip-range", "--client-ca-file", "--tls-cert-file", "--tls-private-key-file", "--authorization-mode",
	"--authorization-config", "--enable-admission-plugins", "--egress-selector-config-file", "--kubeconfig", "--insecure-port",
}

// ValidateCluster checks what the API server's schema cannot: the rules between fields, and with the platform.
func ValidateCluster(hc *v1.HostedCluster, platform v1.PlatformStatus) error {
	if hc.Namespace != "" {
		return fmt.Errorf("a HostedCluster has no namespace")
	}
	if errs := validation.IsDNS1123Label(hc.Name); len(errs) > 0 {
		return fmt.Errorf("the name %q cannot be used: %s", hc.Name, errs[0])
	}
	if err := ValidateUpgrade(hc.Status.Version, hc.Spec.KubernetesVersion); err != nil {
		return err
	}
	if err := validateNetworks(hc, platform.ManagementCIDRs); err != nil {
		return err
	}
	if err := validateEndpoint(hc, platform); err != nil {
		return err
	}
	if err := validateExtraArgs(hc.Spec.ControlPlane); err != nil {
		return err
	}
	for _, m := range hc.Spec.Addons.Manifests {
		if errs := validation.IsDNS1123Subdomain(m.ConfigMapName); len(errs) > 0 {
			return fmt.Errorf("addons.manifests: the ConfigMap name %q cannot be used: %s", m.ConfigMapName, errs[0])
		}
	}
	return nil
}

func validateNetworks(hc *v1.HostedCluster, management []string) error {
	n := hc.Spec.Networking
	pods, err := netip.ParsePrefix(n.PodCIDR)
	if err != nil || !pods.Addr().Is4() || pods.Bits() > 22 {
		return fmt.Errorf("networking.podCIDR %q cannot be used: give an IPv4 network of /22 or larger, as 10.244.0.0/16", n.PodCIDR)
	}
	svcs, err := netip.ParsePrefix(n.ServiceCIDR)
	if err != nil || !svcs.Addr().Is4() || svcs.Bits() > 24 || svcs.Bits() < 12 {
		return fmt.Errorf("networking.serviceCIDR %q cannot be used: give an IPv4 network between /12 and /24, as 10.112.0.0/16", n.ServiceCIDR)
	}
	if pods.Overlaps(svcs) {
		return fmt.Errorf("networking.podCIDR %s and networking.serviceCIDR %s overlap", n.PodCIDR, n.ServiceCIDR)
	}
	// Nodes reach their API server on an address of this cluster: their own networks must not hide it.
	for field, cidr := range map[string]string{"podCIDR": n.PodCIDR, "serviceCIDR": n.ServiceCIDR} {
		if hit, ok := overlapping(cidr, management); ok {
			return fmt.Errorf("networking.%s %s overlaps with this cluster's own network %s: choose another", field, cidr, hit)
		}
	}
	if !strings.Contains(n.DNSDomain, ".") || len(validation.IsDNS1123Subdomain(n.DNSDomain)) > 0 {
		return fmt.Errorf("networking.dnsDomain %q cannot be used: write it as cluster.local", n.DNSDomain)
	}
	for _, s := range slices.Concat(hc.Spec.Isolation.BlockedCIDRs, hc.Spec.Isolation.AllowedCIDRs) {
		if _, err := parseCIDR(s); err != nil {
			return fmt.Errorf("isolation: %w", err)
		}
	}
	for _, n := range hc.Spec.Isolation.AllowedNetworks {
		// An entry that cannot be a name would allow nothing, and nobody would know why.
		if _, err := infra.NetworkName(hc.Name, n); err != nil {
			return fmt.Errorf("isolation.allowedNetworks: %w", err)
		}
	}
	for _, s := range hc.Spec.Isolation.AllowedCIDRs {
		if m, inside := within(s, management); inside {
			return fmt.Errorf("isolation.allowedCIDRs: %s is inside this cluster's own network %s, which is always blocked", s, m)
		}
		if _, inside := within(s, []string{linkLocal}); inside {
			return fmt.Errorf("isolation.allowedCIDRs: %s is inside %s, the link-local addresses, which are always blocked: the metadata service of a cloud answers there", s, linkLocal)
		}
	}
	return nil
}

func validateEndpoint(hc *v1.HostedCluster, platform v1.PlatformStatus) error {
	e := hc.Spec.Endpoint
	if e.Address != "" {
		if _, err := netip.ParseAddr(e.Address); err != nil {
			return fmt.Errorf("endpoint.address %q is not an IP address", e.Address)
		}
	}
	for _, s := range e.AllowedCIDRs {
		if _, err := parseCIDR(s); err != nil {
			return fmt.Errorf("endpoint.allowedCIDRs: %w", err)
		}
	}
	if len(e.AllowedCIDRs) > 0 && e.Type != v1.EndpointLoadBalancer {
		return fmt.Errorf("endpoint.allowedCIDRs works with type LoadBalancer only")
	}
	if e.Port != 0 && e.Type != v1.EndpointNodePort {
		return fmt.Errorf("endpoint.port works with type NodePort only")
	}
	// Kubernetes refuses a Service with another node port, and the port of a cluster that exists cannot be changed.
	if e.Port != 0 && (e.Port < nodePortFirst || e.Port > nodePortLast) {
		return fmt.Errorf("endpoint.port %d cannot be a node port: choose one between %d and %d, or leave it out for a free one", e.Port, nodePortFirst, nodePortLast)
	}
	switch e.Type {
	case v1.EndpointNodePort:
		if e.Address == "" && platform.NodeAddress == "" {
			return fmt.Errorf("no node address was found: set endpoint.address, or nodeAddress in the CloisterConfig")
		}
	case v1.EndpointPassthrough:
		if !platform.Traefik {
			return fmt.Errorf("endpoint type Passthrough needs Traefik (its kind IngressRouteTCP), which this cluster does not have")
		}
		if e.Hostname == "" && platform.IngressDomain == "" {
			return fmt.Errorf("endpoint type Passthrough needs a name: set endpoint.hostname, or ingressDomain in the CloisterConfig")
		}
		if e.Hostname != "" && len(validation.IsDNS1123Subdomain(e.Hostname)) > 0 {
			return fmt.Errorf("endpoint.hostname %q is not a host name", e.Hostname)
		}
	}
	return nil
}

func validateExtraArgs(cp v1.ControlPlaneSpec) error {
	for component, args := range map[string][]string{
		"apiServer": cp.APIServer.ExtraArgs, "controllerManager": cp.ControllerManager.ExtraArgs, "scheduler": cp.Scheduler.ExtraArgs,
	} {
		for _, a := range args {
			name, _, ok := strings.Cut(a, "=")
			if !ok || !strings.HasPrefix(name, "--") {
				return fmt.Errorf("controlPlane.%s.extraArgs: write %q as --name=value", component, a)
			}
			if slices.Contains(managedFlags, name) {
				return fmt.Errorf("controlPlane.%s.extraArgs: Cloister sets %s itself", component, name)
			}
		}
	}
	return nil
}
