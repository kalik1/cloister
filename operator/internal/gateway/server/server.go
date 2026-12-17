// Package server is the gateway's aggregated API server, on k8s.io/apiserver's generic API server: front-proxy
// authentication, a SubjectAccessReview for each call, discovery of gateway.cloister.magesgate.com, the audit log, and
// the calls themselves.
package server

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints"
	"k8s.io/apiserver/pkg/endpoints/discovery"
	"k8s.io/apiserver/pkg/endpoints/request"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/apiserver/pkg/server/dynamiccertificates"
	"k8s.io/apiserver/pkg/server/healthz"
	"k8s.io/apiserver/pkg/util/compatibility"
	"k8s.io/client-go/rest"

	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

// Name is the server's name in its logs and metrics.
const Name = "cloister-gateway"

var (
	// scheme knows the types the server writes itself: discovery and Status.
	scheme = runtime.NewScheme()
	codecs = serializer.NewCodecFactory(scheme)
)

func init() {
	metav1.AddToGroupVersion(scheme, schema.GroupVersion{Version: "v1"})
	scheme.AddUnversionedTypes(schema.GroupVersion{Group: "", Version: "v1"},
		&metav1.Status{}, &metav1.APIVersions{}, &metav1.APIGroupList{}, &metav1.APIGroup{}, &metav1.APIResourceList{})
}

// Config configures the server.
type Config struct {
	// Listener is the secure port.
	Listener net.Listener
	// ServingCert is the serving certificate.
	ServingCert dynamiccertificates.CertKeyContentProvider
	// FrontProxy is the API server's front-proxy settings. If it is a dynamiccertificates.ControllerRunner, the
	// server runs it.
	FrontProxy FrontProxy
	// Authorizer authorizes every call (NewAuthorizer).
	Authorizer authorizer.Authorizer
	// Dispatcher serves the calls.
	Dispatcher *Dispatcher
	// Audit gets one line for each call.
	Audit *slog.Logger
	// ReadyzChecks are added to /readyz, which gates the Service.
	ReadyzChecks []healthz.HealthChecker
	// ShutdownDelay keeps serving for that long after SIGTERM, with /readyz failing, so that the endpoints drop the
	// pod first.
	ShutdownDelay time.Duration
}

// New returns the server. Run it with PrepareRun().RunWithContext.
func New(cfg Config) (*genericapiserver.GenericAPIServer, error) {
	c := genericapiserver.NewConfig(codecs)
	c.EffectiveVersion = compatibility.DefaultBuildEffectiveVersion()
	// The gateway makes no calls to itself, so it needs no loopback client, and with no loopback token there is no
	// token it accepts on its own.
	c.LoopbackClientConfig = &rest.Config{}
	c.EnableProfiling = false
	c.ShutdownDelayDuration = cfg.ShutdownDelay
	c.SecureServing = &genericapiserver.SecureServingInfo{Listener: cfg.Listener, Cert: cfg.ServingCert, MinTLSVersion: tls.VersionTLS12}
	c.Authentication.Authenticator = auditAuthenticator(NewAuthenticator(cfg.FrontProxy))
	// So that the authentication filter removes the front-proxy headers whatever their names.
	c.Authentication.RequestHeaderConfig = requestHeaderConfig(cfg.FrontProxy)
	// The TLS handshake asks for a client certificate of the front-proxy CA.
	if err := c.Authentication.ApplyClientCert(cfg.FrontProxy, c.SecureServing); err != nil {
		return nil, err
	}
	c.Authorization.Authorizer = auditAuthorizer(cfg.Authorizer)
	c.LongRunningFunc = longRunning
	c.BuildHandlerChainFunc = func(h http.Handler, c *genericapiserver.Config) http.Handler {
		return withAudit(genericapiserver.DefaultBuildHandlerChain(h, c), cfg.Audit)
	}
	c.ReadyzChecks = append(c.ReadyzChecks, healthz.NamedCheck("front-proxy-ca", FrontProxyLoaded(cfg.FrontProxy)))
	c.ReadyzChecks = append(c.ReadyzChecks, cfg.ReadyzChecks...)

	cfg.Dispatcher.streams.max = maxStreamsPerUser
	s, err := c.Complete(nil).New(Name, genericapiserver.NewEmptyDelegate())
	if err != nil {
		return nil, err
	}
	if err := installAPI(s, cfg.Dispatcher); err != nil {
		return nil, err
	}
	return s, nil
}

// installAPI adds the group to discovery, in the legacy and in the aggregated format, and serves its paths.
func installAPI(s *genericapiserver.GenericAPIServer, dispatcher http.Handler) error {
	group := api.Group()
	s.DiscoveryGroupManager.AddGroup(group)
	resources, err := endpoints.ConvertGroupVersionIntoToDiscovery(api.Resources())
	if err != nil {
		return fmt.Errorf("aggregated discovery: %w", err)
	}
	s.AggregatedDiscoveryGroupManager.AddGroupVersion(api.GroupName, apidiscoveryv2.APIVersionDiscovery{
		Version: api.Version, Resources: resources, Freshness: apidiscoveryv2.DiscoveryFreshnessCurrent,
	})

	groupPath := "/apis/" + api.GroupName
	versionPath := groupPath + "/" + api.Version
	groupHandler := discovery.NewAPIGroupHandler(codecs, group)
	mux := s.Handler.NonGoRestfulMux
	mux.Handle(groupPath, groupHandler)
	mux.Handle(groupPath+"/", groupHandler)
	mux.Handle(versionPath, discovery.NewAPIVersionHandler(codecs, api.GroupVersion, discovery.APIResourceListerFunc(api.Resources)))
	mux.HandlePrefix(versionPath+"/", dispatcher)
	return nil
}

// longRunning tells the server's filters which calls have no deadline and take no in-flight place: the watches, logs
// and sessions in a hosted cluster. The others end after a minute, as they do in the hosted API server.
func longRunning(r *http.Request, info *request.RequestInfo) bool {
	served, ok := lookup(info)
	if !ok || served.Name != api.SubresourceProxy {
		return false
	}
	target, err := targetOf(r, info.Name)
	return err == nil && target.LongRunning()
}
