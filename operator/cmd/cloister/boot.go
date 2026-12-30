package main

import (
	"context"
	"flag"
	"fmt"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/bootserver"
)

func init() {
	commands["boot"] = command{short: "Run the boot server: gives physical machines their ISO and their node", run: runBoot}
}

func runBoot(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("cloister boot", flag.ContinueOnError)
	o := bootserver.Options{}
	fs.StringVar(&o.Namespace, "namespace", envOr("POD_NAMESPACE", v1.SystemNamespace), "the namespace Cloister runs in")
	fs.StringVar(&o.DataDir, "data-dir", "/data", "directory for the Fedora CoreOS images and the installers of k4all, each about 1 GB for each architecture")
	fs.StringVar(&o.DownloadsDir, "downloads-dir", "/downloads", "directory with the files httpsProxy, noProxy and ca.crt for downloads, each optional")
	fs.StringVar(&o.AgentsDir, "agents-dir", "/agents", "directory of the cloister-linux-<arch> programs the machines run")
	fs.StringVar(&o.HTTPSAddr, "https-bind-address", ":8443", "address for ISOs and for the machines' agents")
	fs.StringVar(&o.HTTPAddr, "http-bind-address", ":8080", "address for network starts, /healthz and /readyz")
	fs.StringVar(&o.StreamsURL, "streams-url", "", "where Fedora CoreOS lists its images; empty: Fedora's own address")
	logs := zap.Options{}
	logs.BindFlags(fs)
	config.RegisterFlags(fs) // --kubeconfig
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&logs)))

	cfg, err := ctrl.GetConfig()
	if err != nil {
		return fmt.Errorf("find the cluster: %w", err)
	}
	// Without a cache: who may have which node is decided on what the API server says now.
	if o.Client, err = client.New(cfg, client.Options{Scheme: controllerScheme()}); err != nil {
		return fmt.Errorf("reach the cluster: %w", err)
	}
	return bootserver.Run(ctx, o)
}
