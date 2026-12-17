package infra

import (
	"context"
	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"os"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"testing"
	"time"
)

// temporary: the controllers against the lab, two namespaces only
func TestRun(t *testing.T) {
	if os.Getenv("RUNLAB") == "" {
		t.Skip()
	}
	ctrl.SetLogger(zap.New(zap.UseDevMode(false)))
	cfg, err := clientcmd.BuildConfigFromFlags("", os.Getenv("KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Impersonate.UserName = "system:serviceaccount:cloister-infra-test:infra-tester"
	s := runtime.NewScheme()
	clientgoscheme.AddToScheme(s)
	infrav1.AddToScheme(s)
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{Scheme: s, Metrics: metricsserver.Options{BindAddress: "0"}, HealthProbeBindAddress: "0",
		Cache: cache.Options{DefaultNamespaces: map[string]cache.Config{"cloister-infra-test": {}, "cloister-infra-test-nodes": {}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := SetupWithManager(mgr, Options{Drivers: map[string]Driver{"vm": NewVMDriver(mgr.GetClient(), mgr.GetAPIReader()), "pod": NewPodDriver(mgr.GetClient(), mgr.GetAPIReader())}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(os.Getenv("RUNLAB")); err != nil {
				cancel()
			}
			time.Sleep(time.Second)
		}
	}()
	if err := mgr.Start(ctx); err != nil {
		t.Fatal(err)
	}
}
