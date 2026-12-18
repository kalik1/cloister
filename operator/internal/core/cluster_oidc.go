package core

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// Resolver finds the addresses of a host name.
type Resolver func(ctx context.Context, host string) ([]string, error)

// issuerMemory keeps the last addresses found for each cluster's identity provider: a name server that is silent for
// a moment must not close the way to a provider that is inside this cluster's networks.
type issuerMemory struct {
	mu    sync.Mutex
	known map[string][]string
}

func (m *issuerMemory) keep(key string, addrs []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.known == nil {
		m.known = map[string][]string{}
	}
	m.known[key] = addrs
}

func (m *issuerMemory) last(key string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.known[key]
}

// issuerAddresses are the addresses of the cluster's identity provider, as this cluster's name service gives them:
// the API server's pod asks the same service.
func (r *clusterRun) issuerAddresses(ctx context.Context) []string {
	o := r.hc.Spec.ControlPlane.OIDC
	if o == nil {
		return nil
	}
	u, err := url.Parse(o.IssuerURL)
	if err != nil || u.Hostname() == "" {
		return nil // refused by the validation, with its reason
	}
	host := u.Hostname()
	if _, err := netip.ParseAddr(host); err == nil {
		return []string{host}
	}
	resolve := r.Resolve
	if resolve == nil {
		resolve = net.DefaultResolver.LookupHost
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	key := r.hc.Name + " " + host
	addrs, err := resolve(ctx, host)
	if err != nil {
		r.remark = firstOf(r.remark, fmt.Sprintf(
			"The address of the identity provider %s cannot be found (%v). If it is inside this cluster's own networks, the API server reaches it only once it can be found", host, err))
		return r.issuers.last(key)
	}
	slices.Sort(addrs)
	r.issuers.keep(key, addrs)
	return addrs
}

// oidcEgress is where the API server may go on the port of its identity provider, whose keys it fetches. The same
// API server calls the webhooks that the people of the hosted cluster register, at any address they write. So this
// opens no more than the nodes of the cluster may reach anyway: the world without this cluster's own networks, the
// link-local addresses and the blocked networks.
//
// The identity provider itself may be inside those networks. Its addresses, and only they, are let through one by
// one. When it is published by this cluster's ingress, the connection is rewritten to a pod of Traefik before the
// policy sees it, so Traefik's HTTPS port is opened too: the API server can then reach every host name of that
// ingress, which is what anybody on the network around this cluster can do. An address that is rewritten to
// another pod (a NodePort, a LoadBalancer Service of this cluster) cannot be named here, and stays closed: publish
// such a provider through the ingress. Link-local addresses stay closed whatever the name resolves to.
func oidcEgress(in policyInput) []networkingv1.NetworkPolicyEgressRule {
	issuerPort := oidcPort(in.Spec.ControlPlane.OIDC.IssuerURL)
	rules := []networkingv1.NetworkPolicyEgressRule{{To: outside(in), Ports: tcpPorts(issuerPort)}}
	closed, _ := normalizeCIDRs(append(append(slices.Clone(in.Management), linkLocal), in.Spec.Isolation.BlockedCIDRs...))
	never := netip.MustParsePrefix(linkLocal)
	var own []networkingv1.NetworkPolicyPeer
	throughIngress := false
	for _, a := range in.Issuer {
		addr, err := netip.ParseAddr(a)
		if err != nil || !addr.Is4() || never.Contains(addr) {
			continue // there is no rule for IPv6 anywhere, so it stays closed
		}
		if _, inside := overlapping(hostCIDR(a), closed); !inside {
			continue // the first rule lets it through
		}
		own = append(own, networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: hostCIDR(a)}})
		throughIngress = throughIngress || (a == in.Ingress && issuerPort == 443)
	}
	if len(own) > 0 {
		rules = append(rules, networkingv1.NetworkPolicyEgressRule{To: own, Ports: tcpPorts(issuerPort)})
	}
	if throughIngress {
		rules = append(rules, networkingv1.NetworkPolicyEgressRule{
			To:    []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}, PodSelector: ptrTo(traefikPods)}},
			Ports: []networkingv1.NetworkPolicyPort{{Protocol: ptrTo(corev1.ProtocolTCP), Port: ptrTo(intstr.FromString(traefikHTTPS))}},
		})
	}
	return rules
}
