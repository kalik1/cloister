package keys

import (
	"context"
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
	"net"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
)

const (
	// The boot media hold the CA, so a new CA ends every media made before it: it lives long.
	caLifetime = 10 * 365 * 24 * time.Hour
	// caRenewBefore is more than any media should live.
	caRenewBefore     = 365 * 24 * time.Hour
	servingLifetime   = 90 * 24 * time.Hour
	servingRenewAfter = 60 * 24 * time.Hour
	clockSkew         = time.Hour
)

// CA returns the boot server's CA certificate in PEM, for the boot media.
func (s *Store) CA(ctx context.Context, now time.Time) ([]byte, error) {
	secret, err := s.ca(ctx, now)
	if err != nil {
		return nil, err
	}
	return secret.Data[corev1.TLSCertKey], nil
}

// Certificate returns the serving certificate for these hosts (names and addresses), signed by the CA. It is made
// again when it gets old, when a host is added, or when the CA changed.
func (s *Store) Certificate(ctx context.Context, hosts []string, now time.Time) (*tls.Certificate, error) {
	ca, err := s.ca(ctx, now)
	if err != nil {
		return nil, err
	}
	authority, err := tls.X509KeyPair(ca.Data[corev1.TLSCertKey], ca.Data[corev1.TLSPrivateKeyKey])
	if err != nil {
		return nil, fmt.Errorf("the Secret %s is damaged: %w", CASecret, err)
	}
	if authority.Leaf, err = x509.ParseCertificate(authority.Certificate[0]); err != nil {
		return nil, err
	}
	make := func() (map[string][]byte, error) { return serving(authority, hosts, now) }

	secret, err := s.ensure(ctx, ServingSecret, corev1.SecretTypeTLS, make)
	if err != nil {
		return nil, err
	}
	if pair, err := usable(secret, authority.Leaf, hosts, now); err == nil {
		return pair, nil
	}
	if secret.Data, err = make(); err != nil {
		return nil, err
	}
	if err := s.Client.Update(ctx, secret); err != nil {
		return nil, wrap(ServingSecret, err)
	}
	return usable(secret, authority.Leaf, hosts, now)
}

func (s *Store) ca(ctx context.Context, now time.Time) (*corev1.Secret, error) {
	make := func() (map[string][]byte, error) { return authority(now) }
	secret, err := s.ensure(ctx, CASecret, corev1.SecretTypeTLS, make)
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(secret.Data[corev1.TLSCertKey], secret.Data[corev1.TLSPrivateKeyKey])
	if err != nil {
		return nil, fmt.Errorf("the Secret %s is damaged (%w). Delete it: Cloister makes a new CA, and the boot media made so far stop working", CASecret, err)
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, err
	}
	if now.Add(caRenewBefore).Before(cert.NotAfter) {
		return secret, nil
	}
	if secret.Data, err = make(); err != nil {
		return nil, err
	}
	return secret, wrap(CASecret, s.Client.Update(ctx, secret))
}

func authority(now time.Time) (map[string][]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	t := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: "Cloister boot server CA"},
		NotBefore: now.Add(-clockSkew), NotAfter: now.Add(caLifetime),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, key.Public(), key)
	if err != nil {
		return nil, err
	}
	return pair(der, key)
}

func serving(ca tls.Certificate, hosts []string, now time.Time) (map[string][]byte, error) {
	if len(hosts) == 0 {
		return nil, errors.New("the boot server does not know its own address yet")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	t := &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: "cloister-boot"},
		// A machine whose clock is a few hours behind must still be able to enrol.
		NotBefore: ca.Leaf.NotBefore, NotAfter: now.Add(servingLifetime),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			t.IPAddresses = append(t.IPAddresses, ip)
		} else {
			t.DNSNames = append(t.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, ca.Leaf, key.Public(), ca.PrivateKey)
	if err != nil {
		return nil, err
	}
	return pair(der, key)
}

func usable(secret *corev1.Secret, ca *x509.Certificate, hosts []string, now time.Time) (*tls.Certificate, error) {
	p, err := tls.X509KeyPair(secret.Data[corev1.TLSCertKey], secret.Data[corev1.TLSPrivateKeyKey])
	if err != nil {
		return nil, err
	}
	if p.Leaf, err = x509.ParseCertificate(p.Certificate[0]); err != nil {
		return nil, err
	}
	if err := p.Leaf.CheckSignatureFrom(ca); err != nil {
		return nil, err
	}
	if now.After(p.Leaf.NotAfter.Add(servingRenewAfter - servingLifetime)) {
		return nil, errors.New("the certificate is old")
	}
	if i := slices.IndexFunc(hosts, func(h string) bool { return p.Leaf.VerifyHostname(h) != nil }); i >= 0 {
		return nil, fmt.Errorf("the certificate is not for %s", hosts[i])
	}
	return &p, nil
}

func pair(der []byte, key *ecdsa.PrivateKey) (map[string][]byte, error) {
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return map[string][]byte{
		corev1.TLSCertKey:       pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		corev1.TLSPrivateKeyKey: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}),
	}, nil
}

func serial() *big.Int {
	b := make([]byte, 16)
	rand.Read(b)
	b[0] &= 0x7f
	return new(big.Int).SetBytes(b)
}
