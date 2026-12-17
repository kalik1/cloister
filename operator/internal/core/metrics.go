package core

import (
	"context"
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/metrics"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

var (
	clustersDesc = prometheus.NewDesc("cloister_hosted_clusters", "Hosted clusters by phase.", []string{"phase"}, nil)
	poolsDesc    = prometheus.NewDesc("cloister_node_pools", "Node pools by phase.", []string{"provider", "phase"}, nil)
	nodesDesc    = prometheus.NewDesc("cloister_pool_nodes", "Nodes of a pool: wanted, existing and ready.", []string{"cluster", "pool", "state"}, nil)
	certDesc     = prometheus.NewDesc("cloister_certificate_expiry_timestamp_seconds", "When a certificate of a control plane ends.", []string{"cluster", "certificate"}, nil)
)

// collector counts from the controller's cache when somebody asks: nothing to keep in step, nothing left behind by
// a deleted cluster.
type collector struct{ client client.Client }

func registerMetrics(c client.Client) error {
	err := metrics.Registry.Register(&collector{client: c})
	var twice prometheus.AlreadyRegisteredError
	if errors.As(err, &twice) {
		return nil
	}
	return err
}

func (c *collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{clustersDesc, poolsDesc, nodesDesc, certDesc} {
		ch <- d
	}
}

func (c *collector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	clusters := &v1.HostedClusterList{}
	if err := c.client.List(ctx, clusters); err != nil {
		ch <- prometheus.NewInvalidMetric(clustersDesc, err)
		return
	}
	byPhase := map[string]float64{}
	for _, hc := range clusters.Items {
		byPhase[firstOf(string(hc.Status.Phase), string(v1.ClusterPending))]++
		for _, cert := range hc.Status.Certificates {
			gauge(certDesc, float64(cert.NotAfter.Unix()), hc.Name, cert.Name)
		}
	}
	for phase, n := range byPhase {
		gauge(clustersDesc, n, phase)
	}
	pools := &v1.NodePoolList{}
	if err := c.client.List(ctx, pools); err != nil {
		ch <- prometheus.NewInvalidMetric(poolsDesc, err)
		return
	}
	counts := map[[2]string]float64{}
	for _, p := range pools.Items {
		counts[[2]string{p.Spec.Provider, firstOf(string(p.Status.Phase), string(v1.PoolPending))}]++
		if p.Spec.Replicas != nil {
			gauge(nodesDesc, float64(*p.Spec.Replicas), p.Spec.ClusterName, p.Name, "wanted")
		}
		gauge(nodesDesc, float64(p.Status.Replicas), p.Spec.ClusterName, p.Name, "existing")
		gauge(nodesDesc, float64(p.Status.ReadyReplicas), p.Spec.ClusterName, p.Name, "ready")
	}
	for k, n := range counts {
		gauge(poolsDesc, n, k[0], k[1])
	}
}
