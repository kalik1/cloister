package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/yaml"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// enginePart is a program Cloister cannot work without.
type enginePart struct {
	Name, Namespace string
	// Deployment is a part of the Deployment's name.
	Deployment string
	// Hint says how to get it.
	Hint string
}

var engineParts = []enginePart{
	{Name: "cluster-api", Namespace: "capi-system", Deployment: "capi-controller-manager", Hint: "install the cloister-engine chart"},
	{Name: "kubeadm-bootstrap", Namespace: "capi-kubeadm-bootstrap-system", Deployment: "capi-kubeadm-bootstrap-controller-manager", Hint: "install the cloister-engine chart"},
	{Name: "kamaji", Namespace: "kamaji-system", Deployment: "kamaji", Hint: "install the cloister-engine chart"},
	{Name: "cert-manager", Namespace: "cert-manager", Deployment: "cert-manager", Hint: "install cert-manager"},
}

// policyEngines are the DaemonSets of the network plugins known to enforce network policies.
var policyEngines = []struct{ DaemonSet, Name string }{
	{"calico-node", "Calico"}, {"canal", "Calico"}, {"rke2-canal", "Calico"}, {"cilium", engineCilium},
	{"antrea-agent", "Antrea"}, {"kube-router", "kube-router"}, {"weave-net", "Weave Net"}, {"ovnkube-node", "OVN-Kubernetes"},
}

// detectEngine looks at the engine's Deployments.
func detectEngine(ctx context.Context, c client.Client) ([]v1.AddonStatus, error) {
	var out []v1.AddonStatus
	for _, p := range engineParts {
		d := &appsv1.Deployment{}
		err := c.Get(ctx, client.ObjectKey{Namespace: p.Namespace, Name: p.Deployment}, d)
		s := v1.AddonStatus{Name: p.Name}
		switch {
		case absent(err):
			s.Message = "not found in namespace " + p.Namespace + ": " + p.Hint
		case err != nil:
			return nil, err
		default:
			s.Version = imageVersion(d)
			s.Ready = d.Status.AvailableReplicas > 0
			if !s.Ready {
				s.Message = fmt.Sprintf("Deployment %s/%s has no running replica", p.Namespace, p.Deployment)
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// imageVersion is the tag of the Deployment's first container.
func imageVersion(d *appsv1.Deployment) string {
	if len(d.Spec.Template.Spec.Containers) == 0 {
		return ""
	}
	image, _, _ := strings.Cut(d.Spec.Template.Spec.Containers[0].Image, "@")
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		return image[i+1:]
	}
	return ""
}

// engineMissing names the parts that do not run.
func engineMissing(engine []v1.AddonStatus) []string {
	var out []string
	for _, e := range engine {
		if !e.Ready {
			out = append(out, e.Name)
		}
	}
	return out
}

// detectPlatform looks at what this cluster offers. Settings of the CloisterConfig win over what is found.
// current is the address of a node that is in use.
func detectPlatform(ctx context.Context, c client.Client, spec v1.CloisterConfigSpec, current string) (v1.PlatformStatus, error) {
	p := v1.PlatformStatus{KubeVirt: serves(c, schema.GroupVersionKind{Group: "kubevirt.io", Version: "v1", Kind: "VirtualMachine"}),
		Traefik: serves(c, gvkIngressRouteTCP)}

	nodes := &corev1.NodeList{}
	if err := c.List(ctx, nodes); err != nil {
		return p, err
	}
	p.NodeAddress = spec.NodeAddress
	if p.NodeAddress == "" {
		p.NodeAddress = nodeAddress(nodes.Items, current)
	}
	p.UserNamespaces = userNamespaces(nodes.Items)

	if err := detectK4all(ctx, c, &p); err != nil {
		return p, err
	}
	if spec.IngressDomain != "" {
		p.IngressDomain = spec.IngressDomain
	}
	var err error
	if p.LoadBalancer, err = detectLoadBalancer(ctx, c); err != nil {
		return p, err
	}
	if p.NetworkPolicyEngine, err = detectPolicyEngine(ctx, c); err != nil {
		return p, err
	}
	if p.DefaultStorageClass, err = defaultStorageClass(ctx, c, spec.Defaults.StorageClassName); err != nil {
		return p, err
	}
	p.ManagementCIDRs, err = managementCIDRs(ctx, c, nodes.Items, spec.ManagementCIDRs)
	return p, err
}

// serves says whether the cluster knows a kind.
func serves(c client.Client, gvk schema.GroupVersionKind) bool {
	_, err := c.RESTMapper().RESTMapping(gvk.GroupKind(), gvk.Version)
	return err == nil
}

// listIfServed lists a kind that may not exist here.
func listIfServed(ctx context.Context, c client.Client, gvk schema.GroupVersionKind) ([]unstructured.Unstructured, error) {
	if !serves(c, gvk) {
		return nil, nil
	}
	l := newList(gvk)
	if err := c.List(ctx, l); err != nil {
		if absent(err) {
			return nil, nil
		}
		return nil, err
	}
	return l.Items, nil
}

// nodeAddress picks the address hosted API servers and the boot server are reached at: a control-plane node's, else any
// node's. current, the one in use, stays while a node has it: boot media and certificates hold it.
func nodeAddress(nodes []corev1.Node, current string) string {
	if current != "" && slices.ContainsFunc(nodes, func(n corev1.Node) bool {
		return slices.Contains(n.Status.Addresses, corev1.NodeAddress{Type: corev1.NodeInternalIP, Address: current})
	}) {
		return current
	}
	nodes = slices.Clone(nodes)
	slices.SortStableFunc(nodes, func(a, b corev1.Node) int {
		_, ca := a.Labels["node-role.kubernetes.io/control-plane"]
		_, cb := b.Labels["node-role.kubernetes.io/control-plane"]
		if ca != cb {
			if ca {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	for _, n := range nodes {
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP {
				return a.Address
			}
		}
	}
	return ""
}

// userNamespaces says whether every node can run pods in a user namespace: one that cannot would break a pod pool.
func userNamespaces(nodes []corev1.Node) bool {
	if len(nodes) == 0 {
		return false
	}
	for _, n := range nodes {
		if !slices.ContainsFunc(n.Status.RuntimeHandlers, func(h corev1.NodeRuntimeHandler) bool {
			return h.Features != nil && h.Features.UserNamespaces != nil && *h.Features.UserNamespaces
		}) {
			return false
		}
	}
	return true
}

func detectK4all(ctx context.Context, c client.Client, p *v1.PlatformStatus) error {
	configs, err := listIfServed(ctx, c, gvkK4allConfig)
	if err != nil || len(configs) == 0 {
		return err
	}
	p.K4all = true
	p.IngressDomain, _, _ = unstructured.NestedString(configs[0].Object, "status", "ingress", "domain")
	p.K4allVersion = k4allVersion(ctx, c)
	return nil
}

// k4allVersion is the tag of k4all's operator.
func k4allVersion(ctx context.Context, c client.Client) string {
	l := &appsv1.DeploymentList{}
	if err := c.List(ctx, l, client.InNamespace("k4all-operator-system")); err != nil {
		return ""
	}
	for i := range l.Items {
		if strings.Contains(l.Items[i].Name, "operator") {
			return imageVersion(&l.Items[i])
		}
	}
	return ""
}

// loadBalancerMetalLB is how the platform's status names MetalLB.
const loadBalancerMetalLB = "MetalLB"

// detectLoadBalancer names what gives LoadBalancer Services an address. MetalLB without an address pool gives none.
func detectLoadBalancer(ctx context.Context, c client.Client) (string, error) {
	pools, err := listIfServed(ctx, c, gvkIPAddressPool)
	if err != nil {
		return "", err
	}
	if len(pools) > 0 {
		return loadBalancerMetalLB, nil
	}
	// Any other provider shows itself by a Service that has an address. MetalLB without a pool never does.
	svcs := &corev1.ServiceList{}
	if err := c.List(ctx, svcs); err != nil {
		return "", err
	}
	for _, s := range svcs.Items {
		if s.Spec.Type == corev1.ServiceTypeLoadBalancer && len(s.Status.LoadBalancer.Ingress) > 0 {
			if s.Spec.LoadBalancerClass != nil {
				return *s.Spec.LoadBalancerClass, nil
			}
			return "LoadBalancer", nil
		}
	}
	return "", nil
}

func detectPolicyEngine(ctx context.Context, c client.Client) (string, error) {
	l := &appsv1.DaemonSetList{}
	if err := c.List(ctx, l); err != nil {
		return "", err
	}
	for _, e := range policyEngines {
		for _, d := range l.Items {
			if d.Name == e.DaemonSet && d.Status.NumberReady > 0 {
				return e.Name, nil
			}
		}
	}
	return "", nil
}

func defaultStorageClass(ctx context.Context, c client.Client, wanted string) (string, error) {
	if wanted != "" {
		return wanted, nil
	}
	l := &storagev1.StorageClassList{}
	if err := c.List(ctx, l); err != nil {
		return "", err
	}
	for _, s := range l.Items {
		if s.Annotations["storageclass.kubernetes.io/is-default-class"] == "true" {
			return s.Name, nil
		}
	}
	return "", nil
}

// managementCIDRs are this cluster's own networks: pods, Services, node addresses and the address of its API server,
// and what the settings add.
func managementCIDRs(ctx context.Context, c client.Client, nodes []corev1.Node, more []string) ([]string, error) {
	all := slices.Clone(more)
	for _, n := range nodes {
		all = append(all, n.Spec.PodCIDRs...)
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP || a.Type == corev1.NodeExternalIP {
				all = append(all, a.Address)
			}
		}
	}
	pools, err := listIfServed(ctx, c, gvkCalicoPool)
	if err != nil {
		return nil, err
	}
	for _, p := range pools {
		if s, _, _ := unstructured.NestedString(p.Object, "spec", "cidr"); s != "" {
			all = append(all, s)
		}
	}
	if serves(c, networkingv1.SchemeGroupVersion.WithKind("ServiceCIDR")) {
		l := &networkingv1.ServiceCIDRList{}
		if err := c.List(ctx, l); err != nil {
			return nil, err
		}
		for _, s := range l.Items {
			all = append(all, s.Spec.CIDRs...)
		}
	}
	kubeadm, err := kubeadmCIDRs(ctx, c, net.DefaultResolver.LookupNetIP)
	if err != nil {
		return nil, err
	}
	all = append(all, kubeadm...)
	out, bad := normalizeCIDRs(all)
	if len(bad) > 0 {
		return nil, fmt.Errorf("these management networks cannot be read: %s", strings.Join(bad, ", "))
	}
	return out, nil
}

// lookupIP finds the addresses of a name, as net.Resolver.LookupNetIP does.
type lookupIP func(ctx context.Context, network, host string) ([]netip.Addr, error)

// lookupTimeout bounds the question to DNS: the platform is looked at every minute.
const lookupTimeout = 5 * time.Second

// kubeadmCIDRs reads the networks kubeadm was given, and the address of the API server that it gave the nodes.
// Clusters made otherwise have no such ConfigMap.
func kubeadmCIDRs(ctx context.Context, c client.Client, lookup lookupIP) ([]string, error) {
	cm := &corev1.ConfigMap{}
	err := c.Get(ctx, client.ObjectKey{Namespace: "kube-system", Name: "kubeadm-config"}, cm)
	if absent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var conf struct {
		ControlPlaneEndpoint string `json:"controlPlaneEndpoint"`
		Networking           struct {
			PodSubnet     string `json:"podSubnet"`
			ServiceSubnet string `json:"serviceSubnet"`
		} `json:"networking"`
	}
	if err := yaml.Unmarshal([]byte(cm.Data["ClusterConfiguration"]), &conf); err != nil {
		return nil, fmt.Errorf("read kube-system/kubeadm-config: %w", err)
	}
	var out []string
	for _, s := range strings.Split(conf.Networking.PodSubnet+","+conf.Networking.ServiceSubnet, ",") {
		if s != "" {
			out = append(out, s)
		}
	}
	endpoint, err := controlPlaneAddresses(ctx, conf.ControlPlaneEndpoint, lookup)
	if err != nil {
		return nil, err
	}
	return append(out, endpoint...), nil
}

// controlPlaneAddresses are the addresses behind kubeadm's controlPlaneEndpoint ("host" or "host:port"). With several
// control-plane nodes it is an address that moves between them (keepalived, kube-vip) or a load balancer: no node
// has it, so the nodes' addresses do not cover it, and a hosted node could reach this cluster's API server there.
//
// A name that DNS does not know gives no address and no error: it may live in /etc/hosts of the nodes only, and
// then spec.managementCIDRs must name the address. DNS that does not answer is an error: the round is tried again,
// and the networks found before stay in the status meanwhile, instead of a list with a hole.
func controlPlaneAddresses(ctx context.Context, endpoint string, lookup lookupIP) ([]string, error) {
	host := strings.TrimSpace(endpoint)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return nil, nil
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return []string{a.Unmap().String()}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	found, err := lookup(ctx, "ip", host)
	var dns *net.DNSError
	if errors.As(err, &dns) && dns.IsNotFound {
		log.FromContext(ctx).Info("The control-plane endpoint of this cluster has no address in DNS, so hosted nodes are not kept from it: add its address to spec.managementCIDRs of the CloisterConfig", "name", host)
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find the address of this cluster's control-plane endpoint %s, which hosted nodes must not reach: %w", host, err)
	}
	var out []string
	for _, a := range found {
		out = append(out, a.Unmap().String())
	}
	return out, nil
}
