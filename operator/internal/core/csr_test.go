package core

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"testing"

	certificatesv1 "k8s.io/api/certificates/v1"
)

// kubeletRequest is what the kubelet of node w1 asks for, before a test changes it.
type kubeletRequest struct {
	cert x509.CertificateRequest
	spec certificatesv1.CertificateSigningRequestSpec
}

func (r *kubeletRequest) object(t *testing.T) *certificatesv1.CertificateSigningRequest {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &r.cert, key)
	if err != nil {
		t.Fatal(err)
	}
	r.spec.Request = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
	return &certificatesv1.CertificateSigningRequest{Spec: r.spec}
}

func TestCheckKubeletCSR(t *testing.T) {
	machines := map[string][]string{"w1": {"w1", "10.100.1.5"}, "w2": {"w2", "10.100.1.6"}}
	for name, c := range map[string]struct {
		change func(*kubeletRequest)
		ok     bool
	}{
		"its own":                    {func(*kubeletRequest) {}, true},
		"another node's name":        {func(r *kubeletRequest) { r.cert.DNSNames = []string{"w2"} }, false},
		"an address of this cluster": {func(r *kubeletRequest) { r.cert.IPAddresses = []net.IP{net.ParseIP("10.96.0.1")} }, false},
		"another node's certificate": {func(r *kubeletRequest) { r.cert.Subject.CommonName = "system:node:w2" }, false},
		"the administrators' group": {func(r *kubeletRequest) {
			r.cert.Subject.Organization = []string{"system:nodes", "system:masters"}
		}, false},
		"a client certificate": {func(r *kubeletRequest) { r.spec.Usages = append(r.spec.Usages, certificatesv1.UsageClientAuth) }, false},
		"a node without Machine": {func(r *kubeletRequest) {
			r.cert.Subject.CommonName, r.spec.Username = "system:node:w3", "system:node:w3"
		}, false},
		"a person":          {func(r *kubeletRequest) { r.spec.Username = "alice" }, false},
		"outside the group": {func(r *kubeletRequest) { r.spec.Groups = nil }, false},
		"no names":          {func(r *kubeletRequest) { r.cert.DNSNames, r.cert.IPAddresses = nil, nil }, false},
	} {
		r := &kubeletRequest{
			cert: x509.CertificateRequest{
				Subject:  pkix.Name{CommonName: "system:node:w1", Organization: []string{"system:nodes"}},
				DNSNames: []string{"w1"}, IPAddresses: []net.IP{net.ParseIP("10.100.1.5")},
			},
			spec: certificatesv1.CertificateSigningRequestSpec{
				Username: "system:node:w1", Groups: []string{"system:nodes", "system:authenticated"}, SignerName: certificatesv1.KubeletServingSignerName,
				Usages: []certificatesv1.KeyUsage{certificatesv1.UsageDigitalSignature, certificatesv1.UsageServerAuth},
			},
		}
		c.change(r)
		if err := checkKubeletCSR(r.object(t), machines); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
