package gateway

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"k8s.io/client-go/rest"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// DefaultSecurePort is the gateway's port, and the Service's targetPort.
const DefaultSecurePort = 8443

// Options configures Run.
type Options struct {
	// RESTConfig is the gateway's own access to the management cluster. Nil: the pod's, or Kubeconfig.
	RESTConfig *rest.Config
	// Kubeconfig is a file to use instead of the pod's ServiceAccount, for development.
	Kubeconfig string
	// BindAddress and SecurePort make the listener. An empty address is every address.
	BindAddress string
	SecurePort  int
	// Namespace and PodName are the pod's, from the downward API.
	Namespace string
	PodName   string
	// ShutdownDelay keeps serving after SIGTERM, while /readyz fails, until the Service has dropped the pod.
	ShutdownDelay time.Duration
	// LogLevel is info or debug. Neither logs a query, a header or a body.
	LogLevel string
}

// AddFlags defines the gateway's flags, and returns the options they fill in when they are parsed.
func AddFlags(fs *flag.FlagSet) *Options {
	o := &Options{}
	fs.StringVar(&o.Kubeconfig, "kubeconfig", "", "kubeconfig file; empty means the pod's ServiceAccount")
	fs.StringVar(&o.BindAddress, "bind-address", "", "address to listen on; empty means all")
	fs.IntVar(&o.SecurePort, "secure-port", DefaultSecurePort, "HTTPS port")
	fs.StringVar(&o.Namespace, "namespace", envOr("POD_NAMESPACE", cloisterv1.SystemNamespace), "the gateway's namespace")
	fs.StringVar(&o.PodName, "pod-name", os.Getenv("POD_NAME"), "this pod's name")
	fs.DurationVar(&o.ShutdownDelay, "shutdown-delay", 5*time.Second, "time to keep serving after SIGTERM, while /readyz fails")
	fs.StringVar(&o.LogLevel, "log-level", "info", "info, or debug: one more line for each call, with its duration in the server's filters")
	return o
}

// Validate checks the options.
func (o *Options) Validate() error {
	var errs []error
	if o.PodName == "" {
		errs = append(errs, errors.New("the pod name is required (--pod-name or POD_NAME)"))
	}
	if o.Namespace == "" {
		errs = append(errs, errors.New("the namespace is required (--namespace or POD_NAMESPACE)"))
	}
	if o.SecurePort <= 0 || o.SecurePort > 65535 {
		errs = append(errs, fmt.Errorf("bad secure port %d", o.SecurePort))
	}
	if _, ok := verbosity[o.LogLevel]; !ok {
		errs = append(errs, fmt.Errorf("--log-level is info or debug, not %q", o.LogLevel))
	}
	return errors.Join(errs...)
}

// verbosity is klog's number for a log level.
var verbosity = map[string]string{"": "0", "info": "0", "debug": "3"}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
