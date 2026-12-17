package hosted

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/grants"
)

// DialFunc opens a TCP connection, as net.Dialer.DialContext.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Connection is the way to one hosted API server, signed in as its administrator. What a call may do is decided by
// the identity it is forwarded with (see Proxy).
type Connection struct {
	Cluster string

	version string
	creds   *credentials
	dial    DialFunc
	// calls carries plain calls and watches, many on one HTTP/2 connection. sessions carries what switches
	// protocol, which HTTP/2 cannot: each has an HTTP/1.1 connection of its own, never used again.
	calls, sessions *http.Transport

	granted bool
}

func newConnection(cluster, version string, creds *credentials, dial DialFunc) *Connection {
	if dial == nil {
		dial = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	transport := func(protocols ...string) *http.Transport {
		return &http.Transport{
			DialContext: dial,
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS12, RootCAs: creds.roots, ServerName: serviceHost(cluster),
				Certificates: []tls.Certificate{creds.client}, NextProtos: protocols,
			},
			TLSHandshakeTimeout: 10 * time.Second,
			// Bodies pass as the hosted API server made them.
			DisableCompression: true,
		}
	}
	calls := transport("h2", "http/1.1")
	calls.ForceAttemptHTTP2 = true
	calls.IdleConnTimeout = 90 * time.Second
	calls.MaxIdleConnsPerHost = 16
	// A control plane that disappears without a word is noticed, and its watches end.
	calls.HTTP2 = &http.HTTP2Config{SendPingTimeout: 30 * time.Second, PingTimeout: 15 * time.Second}

	sessions := transport("http/1.1")
	sessions.DisableKeepAlives = true
	return &Connection{Cluster: cluster, version: version, creds: creds, dial: dial, calls: calls, sessions: sessions}
}

// close lets go of the idle connections. Calls in flight end on their own.
func (c *Connection) close() { c.calls.CloseIdleConnections() }

func (c *Connection) restConfig() *rest.Config {
	return &rest.Config{
		Host: "https://" + c.creds.host, Dial: c.dial, Timeout: 15 * time.Second, UserAgent: "cloister-gateway",
		ContentConfig: rest.ContentConfig{ContentType: runtime.ContentTypeJSON},
		TLSClientConfig: rest.TLSClientConfig{
			CAData: c.creds.caPEM, CertData: c.creds.clientCertPEM, KeyData: c.creds.clientKeyPEM, ServerName: serviceHost(c.Cluster),
		},
	}
}

// Client is the hosted cluster's API, as its administrator, for what the gateway itself writes there.
func (c *Connection) Client() (kubernetes.Interface, error) {
	return kubernetes.NewForConfig(c.restConfig())
}

// ensureGrants applies the RBAC of the gateway's two groups in the hosted cluster, once for each connection. The
// controller keeps it applied; this makes the first call work before the controller got there. A failure does not
// fail the call: an API server that does not answer says so in the call itself.
func (c *Connection) ensureGrants(ctx context.Context) {
	if c.granted {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cl, err := client.New(c.restConfig(), client.Options{Mapper: grantsMapper()})
	if err != nil {
		klog.ErrorS(err, "Preparing the RBAC of a hosted cluster", "cluster", c.Cluster)
		return
	}
	for _, o := range grants.Hosted() {
		//nolint:staticcheck // client.Apply takes the typed objects that the controller applies too.
		if err := cl.Patch(ctx, o, client.Apply, client.FieldOwner(cloisterv1.FieldOwner), client.ForceOwnership); err != nil {
			klog.ErrorS(err, "Applying the RBAC of the gateway's groups in a hosted cluster; trying again later", "cluster", c.Cluster, "object", o.GetName())
			return
		}
	}
	c.granted = true
}
