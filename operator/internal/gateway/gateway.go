// Package gateway is Cloister's gateway: an aggregated API server that gives people the hosted clusters they have
// rights on, without anybody reading a Secret. See docs/access.md.
package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/server/healthz"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/klog/v2"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
	"github.com/kalik1/cloister/operator/internal/gateway/certs"
	"github.com/kalik1/cloister/operator/internal/gateway/hosted"
	"github.com/kalik1/cloister/operator/internal/gateway/server"
)

// The names the chart gives the gateway's objects (charts/cloister/templates/gateway.yaml and rbac-gateway.yaml).
const (
	// ServiceName is the Service the APIService points at. The serving certificate is for it.
	ServiceName = "cloister-gateway"
	// SecretName is the Secret of the gateway's CA and serving certificate, which the gateway makes.
	SecretName = "cloister-gateway-tls"
	// LeaseName is the Lease whose holder renews that certificate.
	LeaseName = "cloister-gateway"
	// APIServiceName is the gateway's APIService. The gateway sets its caBundle.
	APIServiceName = api.Version + "." + api.GroupName
)

// Run serves until ctx ends, then lets the calls in flight finish.
func Run(ctx context.Context, o Options) error {
	if err := o.Validate(); err != nil {
		return err
	}
	var level klog.Level
	if err := level.Set(verbosity[o.LogLevel]); err != nil {
		return err
	}
	config := o.RESTConfig
	if config == nil {
		var err error
		if config, err = clientcmd.BuildConfigFromFlags("", o.Kubeconfig); err != nil {
			return fmt.Errorf("the API server's configuration: %w", err)
		}
	}
	config = rest.AddUserAgent(rest.CopyConfig(config), server.Name)
	// Each forwarded call can take two access reviews: they must not wait for the client's own rate limit.
	config.QPS, config.Burst = 100, 200

	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	dyn, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	reader, err := newReader(config)
	if err != nil {
		return err
	}

	// Certificates first: nothing serves without them.
	el := &elector{}
	certManager := certs.NewManager(certs.Config{
		Client: kube, Namespace: o.Namespace, SecretName: SecretName, DNSNames: serviceDNSNames(o.Namespace),
		APIService: certs.NewAPIServicePatcher(dyn, APIServiceName), IsLeader: el.IsLeader,
	})
	el.cfg = electionConfig(kube, o.Namespace, o.PodName, certManager.StartedLeading)
	go el.run(ctx)
	go certManager.Run(ctx)
	klog.InfoS("Waiting for the gateway's serving certificate", "secret", certManager.Name())
	if err := certManager.WaitLoaded(ctx); err != nil {
		return err
	}

	frontProxy, err := server.NewFrontProxy(kube)
	if err != nil {
		return err
	}
	if err := frontProxy.RunOnce(ctx); err != nil {
		// Not fatal: the controller keeps watching, and /readyz says so.
		klog.ErrorS(err, "Reading the API server's front-proxy settings")
	}
	authz, err := server.NewAuthorizer(kube.AuthorizationV1())
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", net.JoinHostPort(o.BindAddress, strconv.Itoa(o.SecurePort)))
	if err != nil {
		return err
	}
	srv, err := server.New(server.Config{
		Listener: listener, ServingCert: certManager, FrontProxy: frontProxy, Authorizer: authz,
		Dispatcher: &server.Dispatcher{
			Reader: reader, Connector: &hosted.Connector{Reader: reader}, Authorizer: authz,
			Namespace: o.Namespace, Clock: clock.RealClock{},
		},
		// On standard output, as JSON, apart from the gateway's own messages on standard error.
		Audit:         slog.New(slog.NewJSONHandler(os.Stdout, nil)),
		ReadyzChecks:  []healthz.HealthChecker{healthz.NamedCheck("serving-certificate", certManager.Loaded)},
		ShutdownDelay: o.ShutdownDelay,
	})
	if err != nil {
		_ = listener.Close()
		return err
	}
	klog.InfoS("Serving the gateway", "address", listener.Addr().String(), "group", api.GroupVersion.String())
	return srv.PrepareRun().RunWithContext(ctx)
}

// newReader reads the management cluster without a cache: a cache would need the right to list Secrets.
func newReader(config *rest.Config) (client.Reader, error) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, cloisterv1.AddToScheme} {
		if err := add(scheme); err != nil {
			return nil, err
		}
	}
	return client.New(config, client.Options{Scheme: scheme})
}

// serviceDNSNames are the serving certificate's names. The first is the one the API server checks.
func serviceDNSNames(namespace string) []string {
	return []string{
		ServiceName + "." + namespace + ".svc",
		ServiceName + "." + namespace + ".svc.cluster.local",
		ServiceName + "." + namespace,
		ServiceName,
	}
}
