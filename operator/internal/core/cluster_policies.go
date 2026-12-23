package core

import (
	"context"
	"slices"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// linkLocal holds the cloud metadata services, and k4all's own.
const linkLocal = "169.254.0.0/16"

// nsNameLabel is on every namespace, set by the API server.
const nsNameLabel = "kubernetes.io/metadata.name"

// policyInput is what the network policies are made from.
type policyInput struct {
	Cluster    string
	Spec       v1.HostedClusterSpec
	Management []string
	// Endpoint is nil until it is known.
	Endpoint *endpoint
	// SystemNamespace is Cloister's.
	SystemNamespace string
	// KubernetesAPI are the ways to this cluster's own API server, for the autoscaler.
	KubernetesAPI []apiPeer
	// NodePorts the hosted cluster publishes through this cluster.
	NodePorts []int32
	// Issuer are the addresses of the cluster's identity provider, if it has one.
	Issuer []string
	// Ingress is the address at which Traefik publishes this cluster's ingress. Empty: there is no Traefik.
	Ingress string
	// Engine is the network plugin that enforces the policies. Empty: none was found.
	Engine string
}

// engineCilium is Cilium, as the platform names the network plugin that enforces the policies.
const engineCilium = "Cilium"

var gvkCiliumNetworkPolicy = schema.GroupVersionKind{Group: "cilium.io", Version: "v2", Kind: "CiliumNetworkPolicy"}

// traefikPods are the pods of k4all's ingress, in whatever namespace. traefikHTTPS is the name of their HTTPS port.
var traefikPods = metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "traefik"}}

const traefikHTTPS = "websecure"

// networkPolicies are every policy of the two namespaces. Everything is closed both ways, then opened one by one.
func networkPolicies(in policyInput) []*networkingv1.NetworkPolicy {
	cp, nodes := v1.ControlPlaneNamespace(in.Cluster), v1.NodesNamespace(in.Cluster)
	out := []*networkingv1.NetworkPolicy{
		policy(in.Cluster, cp, "default-deny", metav1.LabelSelector{}, []networkingv1.NetworkPolicyIngressRule{}, []networkingv1.NetworkPolicyEgressRule{}),
		policy(in.Cluster, nodes, "default-deny", metav1.LabelSelector{}, []networkingv1.NetworkPolicyIngressRule{}, []networkingv1.NetworkPolicyEgressRule{}),
		policy(in.Cluster, cp, "dns", metav1.LabelSelector{}, nil, []networkingv1.NetworkPolicyEgressRule{dnsEgress()}),
		etcdPolicy(in, cp),
		policy(in.Cluster, cp, "etcd-snapshot", roleSelector(in.Cluster, roleSnapshot), nil, []networkingv1.NetworkPolicyEgressRule{{
			To: []networkingv1.NetworkPolicyPeer{podPeer(roleSelector(in.Cluster, roleEtcd))}, Ports: tcpPorts(2379),
		}}),
		nodesPolicy(in, nodes),
	}
	out = append(out, restorePolicies(in.Cluster)...)
	if in.Endpoint != nil {
		out = append(out, controlPlanePolicy(in, cp), autoscalerPolicy(in, cp))
	}
	return out
}

func etcdPolicy(in policyInput, ns string) *networkingv1.NetworkPolicy {
	self := podPeer(roleSelector(in.Cluster, roleEtcd))
	return policy(in.Cluster, ns, "etcd", roleSelector(in.Cluster, roleEtcd),
		[]networkingv1.NetworkPolicyIngressRule{
			{From: []networkingv1.NetworkPolicyPeer{self}, Ports: tcpPorts(2379, 2380)},
			{From: []networkingv1.NetworkPolicyPeer{
				podPeer(controlPlaneSelector(in.Cluster)), podPeer(roleSelector(in.Cluster, roleSnapshot)),
				podPeer(roleSelector(in.Cluster, roleRestoreVerify)), namespacePeer("kamaji-system"),
			}, Ports: tcpPorts(2379)},
		},
		[]networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{self}, Ports: tcpPorts(2379, 2380)}})
}

// controlPlanePolicy opens the API server and konnectivity. With NodePort and LoadBalancer their callers come from
// anywhere, and the API server asks for credentials. With Passthrough everybody comes through Traefik.
func controlPlanePolicy(in policyInput, ns string) *networkingv1.NetworkPolicy {
	e := in.Endpoint
	ports := tcpPorts(e.Port, e.KonnectivityPort)
	ingress := []networkingv1.NetworkPolicyIngressRule{{Ports: ports}}
	if e.Type == v1.EndpointPassthrough {
		ingress = []networkingv1.NetworkPolicyIngressRule{
			{From: []networkingv1.NetworkPolicyPeer{namespacePeer(v1.NodesNamespace(in.Cluster))}, Ports: ports},
			{From: []networkingv1.NetworkPolicyPeer{
				namespacePeer(in.SystemNamespace), namespacePeer("capi-system"), namespacePeer("capi-kubeadm-bootstrap-system"),
				namespacePeer("kamaji-system"), podPeer(roleSelector(in.Cluster, roleAutoscaler)),
				{NamespaceSelector: &metav1.LabelSelector{}, PodSelector: ptrTo(traefikPods)},
			}, Ports: tcpPorts(e.Port)},
		}
	}
	etcd := networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{podPeer(roleSelector(in.Cluster, roleEtcd))}, Ports: tcpPorts(2379)}
	egress := []networkingv1.NetworkPolicyEgressRule{etcd}
	if in.Spec.ControlPlane.OIDC != nil {
		egress = append(egress, oidcEgress(in)...)
	}
	return policy(in.Cluster, ns, "control-plane", controlPlaneSelector(in.Cluster), ingress, egress)
}

// apiPeer is one way to this cluster's own API server: addresses, and the ports it is reached on there.
type apiPeer struct {
	Addresses []string
	Ports     []int32
}

// autoscalerPolicy lets the cluster autoscaler reach the two API servers it works between. This cluster's own is
// opened on the ports it really has: a policy sees a connection to the Service as one to the API server itself, on
// the port that listens there, and that is 6443 in one distribution and 8443 or 16443 in another.
func autoscalerPolicy(in policyInput, ns string) *networkingv1.NetworkPolicy {
	egress := []networkingv1.NetworkPolicyEgressRule{{
		To: []networkingv1.NetworkPolicyPeer{podPeer(controlPlaneSelector(in.Cluster))}, Ports: tcpPorts(in.Endpoint.Port),
	}}
	for _, way := range in.KubernetesAPI {
		// Without ports the rule would open every port of those addresses.
		if len(way.Addresses) == 0 || len(way.Ports) == 0 {
			continue
		}
		var to []networkingv1.NetworkPolicyPeer
		for _, a := range way.Addresses {
			to = append(to, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: hostCIDR(a)}})
		}
		egress = append(egress, networkingv1.NetworkPolicyEgressRule{To: to, Ports: tcpPorts(way.Ports...)})
	}
	return policy(in.Cluster, ns, "autoscaler", roleSelector(in.Cluster, roleAutoscaler), nil, egress)
}

// nodesPolicy is for every pod of the nodes namespace: there is nothing but nodes, and what prepares their disks.
func nodesPolicy(in policyInput, ns string) *networkingv1.NetworkPolicy {
	everyone := podPeer(metav1.LabelSelector{})
	ingress := []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{everyone}}}
	if len(in.NodePorts) > 0 {
		var ports []networkingv1.NetworkPolicyPort
		for _, p := range in.NodePorts {
			for _, proto := range []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP} {
				ports = append(ports, port(proto, p))
			}
		}
		ingress = append(ingress, networkingv1.NetworkPolicyIngressRule{Ports: ports})
	}
	egress := []networkingv1.NetworkPolicyEgressRule{
		{To: []networkingv1.NetworkPolicyPeer{everyone}},
		dnsEgress(),
	}
	if e := in.Endpoint; e != nil {
		own := []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{nsNameLabel: v1.ControlPlaneNamespace(in.Cluster)}},
			PodSelector:       ptrTo(controlPlaneSelector(in.Cluster)),
		}}
		if e.Address != "" {
			// The published address, for a packet whose destination was not yet rewritten to the pod's.
			own = append(own, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: hostCIDR(e.Address)}})
		}
		egress = append(egress, networkingv1.NetworkPolicyEgressRule{To: own, Ports: tcpPorts(e.Port, e.KonnectivityPort)})
	}
	if in.Spec.Isolation.NetworkPolicies == nil || *in.Spec.Isolation.NetworkPolicies {
		egress = append(egress, networkingv1.NetworkPolicyEgressRule{To: outside(in)})
	} else {
		egress = append(egress, networkingv1.NetworkPolicyEgressRule{})
	}
	return policy(in.Cluster, ns, "nodes", metav1.LabelSelector{}, ingress, egress)
}

// ciliumNodesPolicy opens the nodes' way to their own API server where Cilium enforces the policies and the endpoint
// is a node port. Nil: there is nothing to open.
//
// To Cilium an address of one of this cluster's nodes is the node, not an address: no ipBlock selects it, so the
// published address in nodesPolicy opens nothing there. The kubelet gets through all the same, because Cilium
// rewrites its connection to the control plane's pod when it is opened, and the pod is allowed. A program that
// asks for the Service "kubernetes" inside the hosted cluster does not: the node's own kube-proxy rewrites that
// connection to the published address, after Cilium looked, and the packet leaves for a node. Calico's installer
// is such a program, so without this the nodes never get a pod network.
//
// The two ports are node ports of this hosted cluster's own control plane, the same on every node of this cluster,
// so every node is opened on them, and on nothing else. Cilium adds what this allows to what nodesPolicy allows.
func ciliumNodesPolicy(in policyInput) *unstructured.Unstructured {
	e := in.Endpoint
	if in.Engine != engineCilium || e == nil || e.Type != v1.EndpointNodePort {
		return nil
	}
	var ports []any
	for _, p := range []int32{e.Port, e.KonnectivityPort} {
		if p > 0 {
			ports = append(ports, map[string]any{"port": strconv.Itoa(int(p)), "protocol": "TCP"})
		}
	}
	if len(ports) == 0 {
		return nil
	}
	u := newObject(gvkCiliumNetworkPolicy, v1.NodesNamespace(in.Cluster), "cloister-nodes-api")
	u.SetLabels(clusterLabels(in.Cluster, ""))
	u.Object["spec"] = map[string]any{
		"endpointSelector": map[string]any{},
		"egress": []any{map[string]any{
			"toEntities": []any{"host", "remote-node"},
			"toPorts":    []any{map[string]any{"ports": ports}},
		}},
	}
	return u
}

// outside is the world without this cluster, link-local addresses and the blocked networks; then the exceptions to
// the blocked networks, themselves without this cluster. There is no rule for IPv6, so it stays closed.
//
// An exception that lies within a network that is always closed is left out. "except" takes holes out of a network
// and cannot close one around it, so such an exception would open this cluster, or the metadata service at
// 169.254.169.254, to the nodes. Validation refuses it, but that is not enough: a cluster that runs goes on with a
// spec that validation refuses, and this cluster's networks can change after the hosted cluster was made.
func outside(in policyInput) []networkingv1.NetworkPolicyPeer {
	always, _ := normalizeCIDRs(append(slices.Clone(in.Management), linkLocal))
	blocked, _ := normalizeCIDRs(append(slices.Clone(always), in.Spec.Isolation.BlockedCIDRs...))
	const world = "0.0.0.0/0"
	peers := []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: world, Except: holesIn(world, blocked)}}}
	allowed, _ := normalizeCIDRs(in.Spec.Isolation.AllowedCIDRs)
	for _, a := range allowed {
		if _, closed := within(a, always); closed {
			continue
		}
		peers = append(peers, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: a, Except: holesIn(a, always)}})
	}
	return peers
}

func dnsEgress() networkingv1.NetworkPolicyEgressRule {
	return networkingv1.NetworkPolicyEgressRule{
		To: []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{nsNameLabel: "kube-system"}},
			PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}},
		}},
		Ports: []networkingv1.NetworkPolicyPort{port(corev1.ProtocolUDP, 53), port(corev1.ProtocolTCP, 53)},
	}
}

// policy builds a NetworkPolicy. A nil rule list leaves that direction to the other policies.
func policy(cluster, ns, name string, sel metav1.LabelSelector, in []networkingv1.NetworkPolicyIngressRule, out []networkingv1.NetworkPolicyEgressRule) *networkingv1.NetworkPolicy {
	p := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "cloister-" + name, Namespace: ns, Labels: clusterLabels(cluster, "")},
		Spec:       networkingv1.NetworkPolicySpec{PodSelector: sel, Ingress: in, Egress: out},
	}
	if in != nil {
		p.Spec.PolicyTypes = append(p.Spec.PolicyTypes, networkingv1.PolicyTypeIngress)
	}
	if out != nil {
		p.Spec.PolicyTypes = append(p.Spec.PolicyTypes, networkingv1.PolicyTypeEgress)
	}
	return p
}

func roleSelector(cluster, role string) metav1.LabelSelector {
	return metav1.LabelSelector{MatchLabels: map[string]string{v1.LabelCluster: cluster, v1.LabelRole: role}}
}

// controlPlaneSelector finds Kamaji's pods by Kamaji's own label.
func controlPlaneSelector(cluster string) metav1.LabelSelector {
	return metav1.LabelSelector{MatchLabels: map[string]string{"kamaji.clastix.io/name": tcpName(cluster)}}
}

func podPeer(s metav1.LabelSelector) networkingv1.NetworkPolicyPeer {
	return networkingv1.NetworkPolicyPeer{PodSelector: &s}
}

func namespacePeer(ns string) networkingv1.NetworkPolicyPeer {
	return networkingv1.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{nsNameLabel: ns}}}
}

func port(proto corev1.Protocol, n int32) networkingv1.NetworkPolicyPort {
	return networkingv1.NetworkPolicyPort{Protocol: &proto, Port: ptrTo(intstr.FromInt32(n))}
}

func tcpPorts(ns ...int32) []networkingv1.NetworkPolicyPort {
	var out []networkingv1.NetworkPolicyPort
	for _, n := range ns {
		out = append(out, port(corev1.ProtocolTCP, n))
	}
	return out
}

func hostCIDR(addr string) string {
	p, err := parseCIDR(addr)
	if err != nil {
		return addr
	}
	return p.String()
}

func ptrTo[T any](v T) *T { return &v }

// applyPolicies applies them. They exist also with isolation.networkPolicies off: then the nodes may go anywhere,
// but the control plane stays closed.
func (r *clusterRun) applyPolicies(ctx context.Context) error {
	in := policyInput{
		Cluster: r.hc.Name, Spec: r.hc.Spec, Management: r.platform().ManagementCIDRs, Endpoint: r.endpoint,
		SystemNamespace: r.Options.SystemNamespace, NodePorts: r.publishedPorts, Engine: r.platform().NetworkPolicyEngine,
	}
	in.Issuer = r.issuerAddresses(ctx)
	if r.platform().Traefik {
		in.Ingress = r.platform().NodeAddress
	}
	var err error
	if in.KubernetesAPI, err = kubernetesAddresses(ctx, r.Client); err != nil {
		return err
	}
	var objs []client.Object
	for _, p := range networkPolicies(in) {
		objs = append(objs, p)
	}
	// A cluster whose Cilium does not serve this kind is left as it is: the policies above still close it.
	if p := ciliumNodesPolicy(in); p != nil && serves(r.Client, gvkCiliumNetworkPolicy) {
		objs = append(objs, p)
	}
	return apply(ctx, r.Client, objs...)
}

// kubernetesAddresses are the Service of this cluster's own API server and what is behind it, each with its ports.
func kubernetesAddresses(ctx context.Context, c client.Client) ([]apiPeer, error) {
	svc := &corev1.Service{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: "default", Name: "kubernetes"}, svc); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	front := apiPeer{Addresses: slices.Clone(svc.Spec.ClusterIPs)}
	for _, p := range svc.Spec.Ports {
		front.Ports = append(front.Ports, p.Port)
	}
	l := &discoveryv1.EndpointSliceList{}
	if err := c.List(ctx, l, client.InNamespace("default"), client.MatchingLabels{discoveryv1.LabelServiceName: "kubernetes"}); err != nil {
		return nil, err
	}
	out := []apiPeer{front}
	for _, s := range l.Items {
		behind := apiPeer{}
		for _, e := range s.Endpoints {
			behind.Addresses = append(behind.Addresses, e.Addresses...)
		}
		for _, p := range s.Ports {
			if p.Port != nil {
				behind.Ports = append(behind.Ports, *p.Port)
			}
		}
		out = append(out, behind)
	}
	return out, nil
}
