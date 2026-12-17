package hosted

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"

	"k8s.io/client-go/tools/clientcmd"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/grants"
)

// The keys of Kamaji's administrator kubeconfig Secret that point at the Service of the API server inside this
// cluster, in order of preference. The others point at the address people use.
var kubeconfigKeys = []string{"super-admin.svc", "admin.svc"}

// credentials are how the gateway signs in to one hosted API server.
type credentials struct {
	// host is the Service's name and port.
	host   string
	caPEM  []byte
	roots  *x509.CertPool
	client tls.Certificate
	// clientCertPEM and clientKeyPEM are the same pair, for client-go.
	clientCertPEM, clientKeyPEM []byte
}

// serviceHost is the only name the gateway connects to for a cluster.
func serviceHost(cluster string) string {
	return grants.ControlPlane(cluster) + "." + cloisterv1.ControlPlaneNamespace(cluster) + ".svc"
}

// parseCredentials reads the Secret. It takes the port, the CA and the client certificate out of the kubeconfig and
// nothing else: a kubeconfig can also name a command to run, a proxy or another server, and those are not followed.
func parseCredentials(cluster string, data map[string][]byte) (*credentials, error) {
	var raw []byte
	for _, key := range kubeconfigKeys {
		if raw = data[key]; len(raw) > 0 {
			break
		}
	}
	if len(raw) == 0 {
		return nil, errors.New("it has no kubeconfig for the address inside this cluster")
	}
	config, err := clientcmd.Load(raw)
	if err != nil {
		// The parser's message can quote the file, which holds a key.
		return nil, errors.New("its kubeconfig cannot be read")
	}
	context := config.Contexts[config.CurrentContext]
	if context == nil || config.Clusters[context.Cluster] == nil || config.AuthInfos[context.AuthInfo] == nil {
		return nil, errors.New("its kubeconfig has no usable context")
	}
	server, info := config.Clusters[context.Cluster], config.AuthInfos[context.AuthInfo]

	u, err := url.Parse(server.Server)
	if err != nil || u.Scheme != "https" || u.Hostname() != serviceHost(cluster) || u.Port() == "" {
		return nil, fmt.Errorf("its kubeconfig does not point at https://%s", serviceHost(cluster))
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(server.CertificateAuthorityData) {
		return nil, errors.New("its kubeconfig has no CA certificate")
	}
	pair, err := tls.X509KeyPair(info.ClientCertificateData, info.ClientKeyData)
	if err != nil {
		return nil, errors.New("its kubeconfig has no usable client certificate")
	}
	return &credentials{
		host: net.JoinHostPort(u.Hostname(), u.Port()), caPEM: server.CertificateAuthorityData, roots: roots, client: pair,
		clientCertPEM: info.ClientCertificateData, clientKeyPEM: info.ClientKeyData,
	}, nil
}
