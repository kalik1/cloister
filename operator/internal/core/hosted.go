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

// Pauses after a hosted cluster cost a worker its time: the first, and the longest.
const (
	firstRest = 20 * time.Second
	maxRest   = 5 * time.Minute
	// slowAnswer is from when on a failure counts as time lost. A refused connection fails at once, and costs nothing.
	slowAnswer = 5 * time.Second
)

// hostedClients keeps a client per hosted cluster while its credentials stay the same, and remembers which
// clusters to leave alone for a while.
type hostedClients struct {
	mu      sync.Mutex
	clients map[string]hostedClient
	pauses  map[string]pause
}

// pause is a time in which one cluster is left alone.
type pause struct {
	until time.Time
	// length doubles each time the cluster fails again.
	length time.Duration
}

// resting says whether the cluster is in a pause.
func (h *hostedClients) resting(cluster string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return now.Before(h.pauses[cluster].until)
}

// tired starts a pause, twice as long as the one before. A hosted API server that hangs holds a worker until the
// time limit; if it were asked again in every round, a few such clusters would hold every worker.
func (h *hostedClients) tired(cluster string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	length := min(max(2*h.pauses[cluster].length, firstRest), maxRest)
	if h.pauses == nil {
		h.pauses = map[string]pause{}
	}
	h.pauses[cluster] = pause{until: now.Add(length), length: length}
}

// fine forgets the pauses of a cluster that answered.
func (h *hostedClients) fine(cluster string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.pauses, cluster)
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
	delete(h.pauses, cluster)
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
	cfg.Wrap(limitAnswers(maxHostedAnswer))
	cfg.QPS, cfg.Burst = 50, 100
	return cfg, nil
}
