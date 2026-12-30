package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr/funcr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/core"
	"github.com/kalik1/cloister/operator/internal/policytest"
)

// A cluster without Cluster API and Kamaji, and the rights the chart gives without hosted clusters: the settings, the
// hosts and the boot media are looked after, and no controller complains.
func TestBootServerAlone(t *testing.T) {
	e := policytest.StartWith(t, "hostedClusters.enabled=false")
	ctx, stop := context.WithCancel(t.Context())
	e.Create(t, &corev1.Node{ObjectMeta: policytest.Meta("", "cp1")})
	node := &corev1.Node{}
	if err := e.Admin.Get(ctx, client.ObjectKey{Name: "cp1"}, node); err != nil {
		t.Fatal(err)
	}
	node.Status.Addresses = []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: "192.0.2.10"}}
	if err := e.Admin.Status().Update(ctx, node); err != nil {
		t.Fatal(err)
	}
	media := &v1.BootMedia{ObjectMeta: policytest.Meta(policytest.Namespace, "rack-a"), Spec: v1.BootMediaSpec{Architecture: "x86_64"}}
	e.Create(t, media, &v1.Host{ObjectMeta: policytest.Meta(policytest.Namespace, "machine-1")},
		// As the chart makes it: policytest leaves out what runs.
		&corev1.Service{ObjectMeta: policytest.Meta(policytest.Namespace, "cloister-boot"), Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeNodePort, Ports: []corev1.ServicePort{{Name: "https", Port: 443, NodePort: 30443}}}})

	complaints := &lines{}
	mgr, err := newManager(e.ConfigAs(policytest.Controller), core.Options{
		Version: "test", SystemNamespace: policytest.Namespace, ServiceAccount: policytest.ControllerAccount,
		HostedAPI: core.HostedAPIService, Concurrency: 1, HostedClustersOff: true,
	}, ctrl.Options{
		Metrics: metricsserver.Options{BindAddress: "0"}, Logger: funcr.New(complaints.add, funcr.Options{}),
		LeaderElection: true, LeaderElectionID: "cloister-controller", LeaderElectionNamespace: policytest.Namespace,
	})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- mgr.Start(ctx) }()
	defer func() {
		stop()
		<-ended
	}()

	cfg, host := &v1.CloisterConfig{}, &v1.Host{}
	err = wait.PollUntilContextTimeout(ctx, 200*time.Millisecond, time.Minute, true, func(ctx context.Context) (bool, error) {
		// The controller makes the settings: until then there are none.
		if err := client.IgnoreNotFound(e.Admin.Get(ctx, client.ObjectKey{Name: v1.ConfigName}, cfg)); err != nil {
			return false, err
		}
		if err := e.Admin.Get(ctx, client.ObjectKeyFromObject(media), media); err != nil {
			return false, err
		}
		if err := e.Admin.Get(ctx, client.ObjectKey{Namespace: policytest.Namespace, Name: "machine-1"}, host); err != nil {
			return false, err
		}
		return cfg.Status.BootURL != "" && host.Status.Phase != "" && media.Status.Phase != "", nil
	})
	if err != nil {
		t.Fatalf("%v: settings %+v, host %+v, media %+v; %s", err, cfg.Status, host.Status, media.Status, complaints)
	}
	if cfg.Status.BootURL != "https://192.0.2.10:30443" || !cfg.Spec.Metal.Enabled {
		t.Errorf("the boot server is at %q, bare metal on: %t", cfg.Status.BootURL, cfg.Spec.Metal.Enabled)
	}
	if c := meta.FindStatusCondition(cfg.Status.Conditions, "HostedClusters"); c == nil || c.Reason != "TurnedOff" {
		t.Errorf("nothing says that hosted clusters are off: %+v", cfg.Status.Conditions)
	}
	if c := meta.FindStatusCondition(cfg.Status.Conditions, v1.ConditionEngineReady); c != nil || len(cfg.Status.Engine) > 0 {
		t.Errorf("the settings ask for the engine: %+v %+v", c, cfg.Status.Engine)
	}
	if said := complaints.String(); said != "" {
		t.Errorf("the controllers complain:\n%s", said)
	}
}

// lines are the errors of a log.
type lines struct {
	mu  sync.Mutex
	all []string
}

func (l *lines) add(prefix, args string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if strings.Contains(args, `"error"=`) {
		l.all = append(l.all, prefix+" "+args)
	}
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.all, "\n")
}
