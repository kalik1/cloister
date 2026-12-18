package hosted

import (
	"context"
	"fmt"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/grants"
)

// recheckAfter is how long a connection is used before its Secret is read again: the longest time the gateway goes on
// with credentials that changed, or with a cluster that was deleted.
const recheckAfter = 10 * time.Second

// recheckSoon is how long the Secret is left alone after an answer that may mean that the keys changed. Whoever can
// make a hosted cluster answer so, with a pod or an API of their own, must not make the gateway read the management
// cluster with every call.
const recheckSoon = time.Second

// Connector keeps one connection for each hosted cluster in use. It reads Secrets when they are needed, by name:
// watching them would take the right to list them.
type Connector struct {
	// Reader reads the management cluster, without a cache.
	Reader client.Reader
	// Clock is the time source; nil is the real clock.
	Clock clock.PassiveClock
	// Dial opens the TCP connections; nil is the network. Tests replace it.
	Dial DialFunc

	mu      sync.Mutex
	entries map[string]*entry
}

// entry is a cluster's connection. Its own lock makes the first calls to one cluster wait for each other, not for
// those to another cluster.
type entry struct {
	mu      sync.Mutex
	conn    *Connection
	checked time.Time
}

func (c *Connector) now() time.Time {
	if c.Clock == nil {
		return time.Now()
	}
	return c.Clock.Now()
}

func (c *Connector) entry(cluster string) *entry {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*entry{}
	}
	e := c.entries[cluster]
	if e == nil {
		e = &entry{}
		c.entries[cluster] = e
	}
	return e
}

func (c *Connector) forget(cluster string, e *entry) {
	if e.conn != nil {
		e.conn.close()
		e.conn = nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries[cluster] == e {
		delete(c.entries, cluster)
	}
}

// Get returns the connection to a hosted cluster. Its errors are API statuses for the caller.
func (c *Connector) Get(ctx context.Context, cluster string) (*Connection, error) {
	e := c.entry(cluster)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.conn != nil && c.now().Sub(e.checked) < recheckAfter {
		return e.conn, nil
	}

	// The cluster first: a namespace that only looks like a hosted cluster's is never read.
	if _, err := c.Cluster(ctx, cluster); err != nil {
		if apierrors.IsNotFound(err) {
			c.forget(cluster, e)
		}
		return nil, err
	}
	secret, err := c.secret(ctx, cluster, grants.AdminSecret(cluster))
	if err != nil {
		c.forget(cluster, e)
		return nil, err
	}
	version := string(secret.UID) + "/" + secret.ResourceVersion
	if e.conn == nil || e.conn.version != version {
		creds, err := parseCredentials(cluster, secret.Data)
		if err != nil {
			c.forget(cluster, e)
			klog.ErrorS(err, "Reading a hosted cluster's administrator kubeconfig", "cluster", cluster, "secret", klog.KObj(secret))
			return nil, apierrors.NewServiceUnavailable(fmt.Sprintf(
				"the Secret %s/%s cannot be used: %v", secret.Namespace, secret.Name, err))
		}
		if e.conn != nil {
			e.conn.close()
		}
		e.conn = newConnection(cluster, version, creds, c.Dial)
	}
	e.conn.ensureGrants(ctx)
	e.checked = c.now()
	return e.conn, nil
}

// Invalidate drops a connection that did not work. The next call reads the Secret again.
func (c *Connector) Invalidate(conn *Connection) {
	e := c.entry(conn.Cluster)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.conn == conn {
		c.forget(conn.Cluster, e)
	}
}

// Recheck has the cluster and its Secret read again by the first call after recheckSoon, instead of after
// recheckAfter. The connection stays if they are the same: this is for an answer that may or may not mean that the
// keys changed.
func (c *Connector) Recheck(conn *Connection) {
	e := c.entry(conn.Cluster)
	e.mu.Lock()
	defer e.mu.Unlock()
	if due := c.now().Add(recheckSoon - recheckAfter); e.conn == conn && e.checked.After(due) {
		e.checked = due
	}
}

// Cluster reads a HostedCluster.
func (c *Connector) Cluster(ctx context.Context, name string) (*cloisterv1.HostedCluster, error) {
	hc := &cloisterv1.HostedCluster{}
	err := c.Reader.Get(ctx, types.NamespacedName{Name: name}, hc)
	switch {
	case apierrors.IsNotFound(err):
		return nil, apierrors.NewNotFound(schema.GroupResource{Group: cloisterv1.GroupVersion.Group, Resource: "hostedclusters"}, name)
	case err != nil:
		klog.ErrorS(err, "Reading a HostedCluster", "cluster", name)
		return nil, apierrors.NewServiceUnavailable(fmt.Sprintf("the HostedCluster %s could not be read; try again", name))
	}
	return hc, nil
}

// CA reads the hosted cluster's CA, key included. It is read for each use and never kept.
func (c *Connector) CA(ctx context.Context, cluster string) (certPEM, keyPEM []byte, err error) {
	secret, err := c.secret(ctx, cluster, grants.CASecret(cluster))
	if err != nil {
		return nil, nil, err
	}
	return secret.Data[caCertKey], secret.Data[caKeyKey], nil
}

// The keys of Kamaji's CA Secret.
const (
	caCertKey = "ca.crt"
	caKeyKey  = "ca.key"
)

func (c *Connector) secret(ctx context.Context, cluster, name string) (*corev1.Secret, error) {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Namespace: cloisterv1.ControlPlaneNamespace(cluster), Name: name}
	err := c.Reader.Get(ctx, key, secret)
	switch {
	case apierrors.IsNotFound(err):
		return nil, apierrors.NewServiceUnavailable(fmt.Sprintf(
			"the control plane of %s is not ready yet: its Secret %s does not exist", cluster, key))
	case apierrors.IsForbidden(err):
		klog.ErrorS(err, "The gateway may not read a hosted cluster's Secret", "cluster", cluster, "secret", key)
		return nil, apierrors.NewServiceUnavailable(fmt.Sprintf(
			"the gateway may not read the Secret %s: the Role %s of that namespace is missing. Cloister's controller makes it; check that it runs",
			key, grants.ServiceAccount))
	case err != nil:
		klog.ErrorS(err, "Reading a hosted cluster's Secret", "cluster", cluster, "secret", key)
		return nil, apierrors.NewServiceUnavailable(fmt.Sprintf("the Secret %s could not be read; try again", key))
	}
	return secret, nil
}
