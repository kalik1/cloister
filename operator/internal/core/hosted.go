package core

import (
	"context"
	"fmt"
	"sync"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kalik1/cloister/operator/internal/gateway/grants"
)

// hostedTimeout bounds every request to a hosted API server: one that hangs must not hold up the others.
const hostedTimeout = 15 * time.Second

// hostedClients keeps a client per hosted cluster while its credentials stay the same.
type hostedClients struct {
	mu      sync.Mutex
	clients map[string]hostedClient
}

type hostedClient struct {
	key string
	c   client.Client
}

// hosted is an administrator's client of the hosted cluster.
func (r *clusterRun) hosted(ctx context.Context) (client.Client, error) {
	s, err := r.kamajiSecret(ctx, grants.AdminSecret(r.hc.Name))
	if err != nil {
		return nil, err
	}
	server := r.serviceURL()
	if r.Options.HostedAPI == HostedAPIEndpoint {
		server = r.endpoint.URL()
	}
	key := s.ResourceVersion + " " + server
	r.clients.mu.Lock()
	defer r.clients.mu.Unlock()
	if have, ok := r.clients.clients[r.hc.Name]; ok && have.key == key {
		return have.c, nil
	}
	cfg, err := hostedConfig(s.Data["admin.conf"], server)
	if err != nil {
		return nil, fmt.Errorf("connect to the hosted cluster: %w", err)
	}
	c, err := client.New(cfg, client.Options{Scheme: r.Scheme()})
	if err != nil {
		return nil, fmt.Errorf("connect to the hosted cluster: %w", err)
	}
	if r.clients.clients == nil {
		r.clients.clients = map[string]hostedClient{}
	}
	r.clients.clients[r.hc.Name] = hostedClient{key: key, c: c}
	return c, nil
}

// forget drops the client of a cluster that is gone.
func (h *hostedClients) forget(cluster string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, cluster)
}

func hostedConfig(raw []byte, server string) (*rest.Config, error) {
	kubeconfig, err := kubeconfigFor(raw, server)
	if err != nil {
		return nil, err
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(kubeconfig)
	if err != nil {
		return nil, err
	}
	cfg.Timeout, cfg.UserAgent = hostedTimeout, "cloister-controller"
	cfg.QPS, cfg.Burst = 50, 100
	return cfg, nil
}
