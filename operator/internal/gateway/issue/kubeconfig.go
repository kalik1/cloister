package issue

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

const (
	// maxUserName is the longest user name a certificate is made for: a ServiceAccount's full name fits.
	maxUserName = 512
	// backdate covers clocks that lag behind this one.
	backdate = 5 * time.Minute
)

// CheckRole returns the wanted role, viewer when none is given.
func CheckRole(role api.Role) (api.Role, error) {
	switch role {
	case "":
		return api.RoleViewer, nil
	case api.RoleViewer, api.RoleAdmin:
		return role, nil
	}
	return "", apierrors.NewBadRequest(`role must be "viewer" or "admin"`)
}

// Kubeconfig issues a kubeconfig of the hosted cluster for a person: a new key, and a client certificate signed by
// the cluster's CA that names the person and the role's group. serial identifies the certificate in the audit log.
func Kubeconfig(hc *cloisterv1.HostedCluster, caCertPEM, caKeyPEM []byte, userName string, req api.KubeconfigRequest, now time.Time) (resp *api.KubeconfigResponse, serial string, err error) {
	role, err := CheckRole(req.Role)
	if err != nil {
		return nil, "", err
	}
	ttl, err := lifetime(req.TTLSeconds, api.DefaultKubeconfigTTL, api.MinKubeconfigTTL, api.MaxKubeconfigTTL)
	if err != nil {
		return nil, "", err
	}
	if userName == "" || len(userName) > maxUserName || strings.ContainsFunc(userName, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return nil, "", apierrors.NewBadRequest(fmt.Sprintf("your user name cannot go into a certificate: it must have 1 to %d characters", maxUserName))
	}
	server, err := endpoint(hc)
	if err != nil {
		return nil, "", err
	}
	certPEM, keyPEM, cert, err := clientCertificate(caCertPEM, caKeyPEM, api.UserPrefix+userName, role.Group(), now, ttl)
	if err != nil {
		return nil, "", apierrors.NewServiceUnavailable(fmt.Sprintf("no certificate could be made for %s: %v", hc.Name, err))
	}

	user, context := "cloister-"+hc.Name+"-"+string(role), hc.Name+"-"+string(role)
	config := clientcmdapi.NewConfig()
	config.Clusters[hc.Name] = &clientcmdapi.Cluster{Server: "https://" + server, CertificateAuthorityData: caCertPEM}
	config.AuthInfos[user] = &clientcmdapi.AuthInfo{ClientCertificateData: certPEM, ClientKeyData: keyPEM}
	config.Contexts[context] = &clientcmdapi.Context{Cluster: hc.Name, AuthInfo: user}
	config.CurrentContext = context
	out, err := clientcmd.Write(*config)
	if err != nil {
		return nil, "", apierrors.NewInternalError(errors.New("the kubeconfig could not be written"))
	}
	return &api.KubeconfigResponse{Kubeconfig: string(out), ExpiresAt: metav1.NewTime(cert.NotAfter)}, cert.SerialNumber.Text(16), nil
}

// clientCertificate makes a key and a certificate that can sign in as a client and nothing else. It never outlives
// the CA.
func clientCertificate(caCertPEM, caKeyPEM []byte, commonName, group string, now time.Time, ttl time.Duration) (certPEM, keyPEM []byte, cert *x509.Certificate, err error) {
	ca, err := tls.X509KeyPair(caCertPEM, caKeyPEM)
	if err != nil {
		return nil, nil, nil, errors.New("its CA Secret has no usable certificate and key")
	}
	signer, ok := ca.PrivateKey.(crypto.Signer)
	if !ok || !ca.Leaf.IsCA {
		return nil, nil, nil, errors.New("its CA Secret does not hold a CA that can sign")
	}
	notAfter := now.Add(ttl)
	if notAfter.After(ca.Leaf.NotAfter) {
		notAfter = ca.Leaf.NotAfter
	}
	if notAfter.Sub(now) < api.MinKubeconfigTTL {
		return nil, nil, nil, fmt.Errorf("its CA ends on %s: renew it first", ca.Leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, nil, err
	}
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber:          serial.Add(serial, big.NewInt(1)),
		Subject:               pkix.Name{CommonName: commonName, Organization: []string{group}},
		NotBefore:             now.Add(-backdate),
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}, ca.Leaf, key.Public(), signer)
	if err != nil {
		return nil, nil, nil, err
	}
	if cert, err = x509.ParseCertificate(der); err != nil {
		return nil, nil, nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), cert, nil
}
