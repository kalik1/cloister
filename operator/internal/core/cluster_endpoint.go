package core

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net"
	"net/url"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// annotationEndpointType remembers, on the TenantControlPlane, how the cluster was published.
const annotationEndpointType = "cloister.magesgate.com/endpoint-type"

const (
	apiPort          = int32(6443)
	konnectivityPort = int32(8132)
	nodePortFirst    = int32(30000)
	nodePortLast     = int32(32767)
)

// endpoint is where a hosted API server answers.
type endpoint struct {
	Type v1.EndpointType
	// Address is the IP nodes use. Empty while the load balancer has not given one.
	Address string
	Port    int32
	// Hostname people use with Passthrough, on port 443.
	Hostname         string
	KonnectivityPort int32
}

// URL is the endpoint people use. Empty while it is not known.
func (e *endpoint) URL() string {
	switch {
	case e.Type == v1.EndpointPassthrough:
		return "https://" + e.Hostname + ":443"
	case e.Address == "":
		return ""
	default:
		return "https://" + net.JoinHostPort(e.Address, strconv.Itoa(int(e.Port)))
	}
}

// resolveEndpoint finds the endpoint from the wish and from the control plane that may exist. It never moves one
// that exists: every node has its address in its own configuration.
func (r *clusterRun) resolveEndpoint(ctx context.Context, tcp *unstructured.Unstructured) (*endpoint, error) {
	want := r.hc.Spec.Endpoint
	e := &endpoint{Type: want.Type, Address: want.Address, Port: apiPort, KonnectivityPort: konnectivityPort}
	if want.Type == v1.EndpointPassthrough {
		e.Hostname = firstOf(want.Hostname, "api."+r.hc.Name+"."+r.platform().IngressDomain)
	}
	if tcp != nil {
		return existingEndpoint(want, e.Hostname, tcp)
	}
	if want.Type == v1.EndpointNodePort {
		e.Address = firstOf(want.Address, r.platform().NodeAddress)
		ports, err := r.freeNodePorts(ctx, want.Port)
		if err != nil {
			return nil, err
		}
		e.Port, e.KonnectivityPort = ports[0], ports[1]
	}
	return e, nil
}

func existingEndpoint(want v1.EndpointSpec, hostname string, tcp *unstructured.Unstructured) (*endpoint, error) {
	have := &endpoint{Type: v1.EndpointType(tcp.GetAnnotations()[annotationEndpointType]), Hostname: hostname}
	have.Address, _, _ = unstructured.NestedString(tcp.Object, "spec", "networkProfile", "address")
	have.Port = int32(nestedInt(tcp.Object, "spec", "networkProfile", "port"))
	have.KonnectivityPort = int32(nestedInt(tcp.Object, "spec", "addons", "konnectivity", "server", "port"))
	if have.Address == "" {
		// A load balancer's address, or the Service's: Kamaji reports it.
		if s, _, _ := unstructured.NestedString(tcp.Object, "status", "controlPlaneEndpoint"); s != "" {
			if host, _, err := net.SplitHostPort(s); err == nil {
				have.Address = host
			}
		}
	}
	const back = "and its nodes know it by that: set it back"
	switch {
	case have.Type != want.Type:
		return have, &specError{Field: "endpoint.type", Text: fmt.Sprintf("the cluster was made with %s, %s", have.Type, back)}
	case want.Address != "" && have.Address != "" && want.Address != have.Address:
		return have, &specError{Field: "endpoint.address", Text: fmt.Sprintf("the cluster was made with %s, %s", have.Address, back)}
	case want.Port != 0 && want.Port != have.Port:
		return have, &specError{Field: "endpoint.port", Text: fmt.Sprintf("the cluster was made with %d, %s", have.Port, back)}
	}
	return have, nil
}

// freeNodePorts finds a port for the API server and one for konnectivity. Ports promised to other clusters count as
// taken, also when their Service is not there yet.
func (r *clusterRun) freeNodePorts(ctx context.Context, wanted int32) ([2]int32, error) {
	taken := map[int32]bool{}
	svcs := &corev1.ServiceList{}
	if err := r.List(ctx, svcs); err != nil {
		return [2]int32{}, err
	}
	for _, s := range svcs.Items {
		for _, p := range s.Spec.Ports {
			taken[p.NodePort] = true
		}
		taken[s.Spec.HealthCheckNodePort] = true
	}
	tcps, err := listIfServed(ctx, r.Client, gvkTenantControlPlane)
	if err != nil {
		return [2]int32{}, err
	}
	for _, t := range tcps {
		taken[int32(nestedInt(t.Object, "spec", "networkProfile", "port"))] = true
		taken[int32(nestedInt(t.Object, "spec", "addons", "konnectivity", "server", "port"))] = true
	}
	return pickPorts(wanted, taken, rand.Int32N)
}

func pickPorts(wanted int32, taken map[int32]bool, random func(int32) int32) ([2]int32, error) {
	out := [2]int32{wanted, 0}
	if wanted != 0 {
		if taken[wanted] {
			return out, &specError{Field: "endpoint.port", Text: fmt.Sprintf("port %d is in use: choose another, or 0 for a free one", wanted)}
		}
		taken[wanted] = true
	}
	span := nodePortLast - nodePortFirst + 1
	for i := range out {
		if out[i] != 0 {
			continue
		}
		start := random(span)
		for n := range span {
			if p := nodePortFirst + (start+n)%span; !taken[p] {
				out[i], taken[p] = p, true
				break
			}
		}
		if out[i] == 0 {
			return out, fmt.Errorf("no node port between %d and %d is free", nodePortFirst, nodePortLast)
		}
	}
	return out, nil
}

// ingressRoute passes the TLS connections for the host name through Traefik, unopened.
func ingressRoute(cluster string, e *endpoint) client.Object {
	u := newObject(gvkIngressRouteTCP, v1.ControlPlaneNamespace(cluster), tcpName(cluster))
	u.SetLabels(clusterLabels(cluster, roleControlPlane))
	u.Object["spec"] = map[string]any{
		"entryPoints": []any{"websecure"},
		"routes": []any{map[string]any{
			"match":    fmt.Sprintf("HostSNI(`%s`)", e.Hostname),
			"services": []any{map[string]any{"name": tcpName(cluster), "port": int64(e.Port)}},
		}},
		"tls": map[string]any{"passthrough": true},
	}
	return u
}

// endpointAddresses are the addresses behind a Service.
func endpointAddresses(ctx context.Context, c client.Client, ns, service string) ([]string, error) {
	l := &discoveryv1.EndpointSliceList{}
	if err := c.List(ctx, l, client.InNamespace(ns), client.MatchingLabels{discoveryv1.LabelServiceName: service}); err != nil {
		return nil, err
	}
	var out []string
	for _, s := range l.Items {
		for _, e := range s.Endpoints {
			out = append(out, e.Addresses...)
		}
	}
	return out, nil
}

func oidcPort(issuer string) int32 {
	if u, err := url.Parse(issuer); err == nil && u.Port() != "" {
		if n, err := strconv.ParseInt(u.Port(), 10, 32); err == nil {
			return int32(n)
		}
	}
	return 443
}
