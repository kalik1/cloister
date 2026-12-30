// Package address finds where machines outside the cluster reach the boot server.
package address

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

const (
	// ServiceName of the boot server in cloister-system.
	ServiceName = "cloister-boot"
	// PortHTTPS and PortHTTP are the names of the Service's ports.
	PortHTTPS = "https"
	PortHTTP  = "http"
)

// URLs of the boot server.
type URLs struct {
	// HTTPS is CloisterConfig.status.bootURL.
	HTTPS string
	// HTTP is what iPXE uses.
	HTTP string
	// Host is the name or address in both.
	Host string
}

// ErrUnknown means the settings do not say the address and the cluster does not either.
var ErrUnknown = errors.New("the boot server's address is not known: set spec.metal.externalURL in the CloisterConfig")

// Resolve reads the CloisterConfig's externalURL, or builds the address from the Service: its load balancer's, or
// a node's with the node port.
func Resolve(ctx context.Context, c client.Reader, namespace string) (URLs, error) {
	cfg := &v1alpha1.CloisterConfig{}
	if err := c.Get(ctx, client.ObjectKey{Name: v1alpha1.ConfigName}, cfg); err != nil {
		return URLs{}, fmt.Errorf("read the CloisterConfig: %w", err)
	}
	svc := &corev1.Service{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ServiceName}, svc); err != nil {
		return URLs{}, fmt.Errorf("read the boot server's Service: %w", err)
	}
	return resolve(cfg, svc)
}

func resolve(cfg *v1alpha1.CloisterConfig, svc *corev1.Service) (URLs, error) {
	node := cfg.Spec.NodeAddress
	if node == "" {
		node = cfg.Status.Platform.NodeAddress
	}
	host, port := node, func(p corev1.ServicePort) int32 { return p.NodePort }
	if lb := balancer(svc); lb != "" {
		host, port = lb, func(p corev1.ServicePort) int32 { return p.Port }
	}

	var https, http int32
	for _, p := range svc.Spec.Ports {
		switch p.Name {
		case PortHTTPS:
			https = port(p)
		case PortHTTP:
			http = port(p)
		}
	}
	out := URLs{}
	if cfg.Spec.Metal.ExternalURL != "" {
		u, err := url.Parse(cfg.Spec.Metal.ExternalURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" {
			return URLs{}, fmt.Errorf("spec.metal.externalURL %q of the CloisterConfig must be an https:// address", cfg.Spec.Metal.ExternalURL)
		}
		host = u.Hostname()
		out.HTTPS = (&url.URL{Scheme: "https", Host: u.Host}).String()
	} else if host != "" && https != 0 {
		out.HTTPS = "https://" + net.JoinHostPort(host, strconv.Itoa(int(https)))
	}
	if host == "" || out.HTTPS == "" {
		return URLs{}, ErrUnknown
	}
	if !plain(host) {
		return URLs{}, fmt.Errorf("the boot server's address %q is no IP address and no host name: correct spec.metal.externalURL or spec.nodeAddress in the CloisterConfig", host)
	}
	if http != 0 {
		out.HTTP = "http://" + net.JoinHostPort(host, strconv.Itoa(int(http)))
	}
	out.Host = host
	return out, nil
}

// hostname is stricter than the names a DNS server takes.
var hostname = regexp.MustCompile(`\A[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?\z`)

// plain tells whether host is an IP address or a name, and nothing else. The address goes into scripts that run as root
// on every machine, and into a kernel's command line; url.Parse lets a shell's own signs stand in a host.
func plain(host string) bool { return net.ParseIP(host) != nil || hostname.MatchString(host) }

func balancer(svc *corev1.Service) string {
	for _, i := range svc.Status.LoadBalancer.Ingress {
		if i.IP != "" {
			return i.IP
		}
		if i.Hostname != "" {
			return i.Hostname
		}
	}
	return ""
}
