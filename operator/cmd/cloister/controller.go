package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/core"
	"github.com/kalik1/cloister/operator/internal/infra"
	"github.com/kalik1/cloister/operator/internal/metal"
)

func init() {
	commands["controller"] = command{short: "Run the controllers: clusters, node pools, providers and machines", run: runController}
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func runController(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("cloister controller", flag.ContinueOnError)
	o := core.Options{Version: version}
	var metricsAddr, healthAddr, hostedAPI string
	var leaderElect bool
	fs.StringVar(&metricsAddr, "metrics-bind-address", ":8080", "address of the metrics; 0 turns them off")
	fs.StringVar(&healthAddr, "health-probe-bind-address", ":8081", "address of /healthz and /readyz")
	fs.BoolVar(&leaderElect, "leader-elect", false, "let one of several replicas work at a time")
	fs.StringVar(&o.SystemNamespace, "namespace", envOr("POD_NAMESPACE", v1.SystemNamespace), "the namespace Cloister runs in")
	fs.StringVar(&o.ServiceAccount, "service-account", "cloister-controller", "the controller's ServiceAccount, which gets its rights in each cluster's namespaces")
	fs.StringVar(&hostedAPI, "hosted-api", string(core.HostedAPIService), "way to the hosted API servers: service, or endpoint when the controller runs outside the cluster")
	fs.IntVar(&o.Concurrency, "concurrency", 4, "clusters and pools worked on at the same time")
	fs.StringVar(&o.Image, "image", "", "Cloister's own image, which the Jobs of a restore run; without it no snapshot can be restored")
	fs.StringVar((*string)(&o.ImagePullPolicy), "image-pull-policy", "", "pull policy of --image: Always, IfNotPresent or Never")
	fs.Func("image-pull-secret", "a pull secret of --image in --namespace; may be given several times", func(name string) error {
		o.ImagePullSecrets = append(o.ImagePullSecrets, name)
		return nil
	})
	fs.StringVar(&o.HeadlampNamespace, "headlamp-namespace", "", "the namespace Headlamp runs in: the hosted clusters that ask for it are listed there for Headlamp; empty keeps no list")
	fs.StringVar(&o.HeadlampClusterName, "headlamp-cluster-name", "main", "the name Headlamp gives this cluster: a hosted cluster of that name is not listed")
	hosted := fs.Bool("hosted-clusters", true, "run the controllers of hosted clusters. false: only the settings, the hosts and their boot media are looked after, and neither Cluster API nor Kamaji is needed")
	logs := zap.Options{}
	logs.BindFlags(fs)
	config.RegisterFlags(fs) // --kubeconfig
	if err := fs.Parse(args); err != nil {
		return err
	}
	o.HostedAPI = core.HostedAPIPath(hostedAPI)
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&logs)))

	cfg, err := ctrl.GetConfig()
	if err != nil {
		return fmt.Errorf("find the cluster: %w", err)
	}
	cfg.QPS, cfg.Burst = 50, 100
	o.HostedClustersOff = !*hosted
	mgr, err := newManager(cfg, o, ctrl.Options{
		Metrics: metricsserver.Options{BindAddress: metricsAddr}, HealthProbeBindAddress: healthAddr,
		LeaderElection: leaderElect, LeaderElectionID: "cloister-controller", LeaderElectionNamespace: o.SystemNamespace,
		LeaderElectionReleaseOnCancel: true,
		// Longer than the defaults (15 s, 10 s, 2 s): the API server of a small cluster with one disk is sometimes silent
		// for that long, and nothing is gained by starting over then. A clean stop hands over at once all the same.
		LeaseDuration: ptr.To(60 * time.Second), RenewDeadline: ptr.To(40 * time.Second), RetryPeriod: ptr.To(5 * time.Second),
	})
	if err != nil {
		return err
	}
	if err := mgr.AddHealthzCheck("ping", healthz.Ping); err != nil {
		return err
	}
	if err := mgr.AddReadyzCheck("ping", healthz.Ping); err != nil {
		return err
	}
	return mgr.Start(ctx)
}

// newManager prepares the controllers. Without hosted clusters only those of the settings, the hosts and the boot media
// run: nothing then waits for a kind of the engine, or asks for one.
func newManager(cfg *rest.Config, o core.Options, m ctrl.Options) (ctrl.Manager, error) {
	uncached := core.Uncached()
	if o.HostedClustersOff {
		uncached = core.UncachedAlone()
	}
	m.Scheme = controllerScheme()
	m.Client = client.Options{Cache: &client.CacheOptions{DisableFor: uncached, Unstructured: true}}
	mgr, err := ctrl.NewManager(cfg, m)
	if err != nil {
		return nil, fmt.Errorf("prepare the controllers: %w", err)
	}
	if err := core.SetupWithManager(mgr, o); err != nil {
		return nil, err
	}
	metalOptions := metal.Options{Namespace: o.SystemNamespace, HostedClustersOff: o.HostedClustersOff}
	if err := metal.SetupWithManager(mgr, metalOptions); err != nil || o.HostedClustersOff {
		return mgr, err
	}
	return mgr, infra.SetupWithManager(mgr, infra.Options{Drivers: map[string]infra.Driver{
		v1.ProviderVM:    infra.NewVMDriver(mgr.GetClient(), mgr.GetAPIReader()),
		v1.ProviderPod:   infra.NewPodDriver(mgr.GetClient(), mgr.GetAPIReader()),
		v1.ProviderMetal: metal.NewDriver(mgr.GetClient(), mgr.GetAPIReader(), metalOptions),
	}})
}

func controllerScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(s))
	utilruntime.Must(v1.AddToScheme(s))
	utilruntime.Must(infrav1.AddToScheme(s))
	utilruntime.Must(k4allv1.AddToScheme(s))
	return s
}
