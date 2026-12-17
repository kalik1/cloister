package core

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"time"
)

const (
	caLifetime   = 10 * 365 * 24 * time.Hour
	leafLifetime = 365 * 24 * time.Hour
	// caRenewBefore and leafRenewBefore leave a controller that was off for weeks the time to renew.
	caRenewBefore   = 2 * 365 * 24 * time.Hour
	leafRenewBefore = 120 * 24 * time.Hour
)

// keyPair is a certificate and its key, in PEM.
type keyPair struct{ Cert, Key []byte }

// leafSpec is a certificate that a CA signs.
type leafSpec struct {
	CommonName string
	DNSNames   []string
	Usages     []x509.ExtKeyUsage
}

// ensureCA returns the CA, made new when there is none and signed again, with the same key, when it nears its end:
// certificates it signed stay valid through the renewal.
func ensureCA(have keyPair, commonName string, now time.Time) (keyPair, bool, error) {
	var key *ecdsa.PrivateKey
	if len(have.Key) > 0 || len(have.Cert) > 0 {
		cert, k, err := parsePair(have)
		if err != nil {
			// A new CA would cut off a running etcd from its data's clients: a person must look.
			return have, false, fmt.Errorf("the stored CA cannot be read: %w", err)
		}
		if now.Add(caRenewBefore).Before(cert.NotAfter) {
			return have, false, nil
		}
		key = k
	} else {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return keyPair{}, false, err
		}
		key = k
	}
	tmpl, err := certTemplate(commonName, now, caLifetime)
	if err != nil {
		return keyPair{}, false, err
	}
	tmpl.IsCA, tmpl.BasicConstraintsValid = true, true
	tmpl.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature
	out, err := sign(tmpl, tmpl, key, key)
	return out, err == nil, err
}

// ensureLeaf returns the certificate, made again when it is missing, near its end, signed by another CA or made for
// other names.
func ensureLeaf(have, ca keyPair, spec leafSpec, now time.Time) (keyPair, bool, error) {
	caCert, caKey, err := parsePair(ca)
	if err != nil {
		return keyPair{}, false, fmt.Errorf("the CA cannot be read: %w", err)
	}
	if leafIsGood(have, caCert, spec, now) {
		return have, false, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return keyPair{}, false, err
	}
	tmpl, err := certTemplate(spec.CommonName, now, leafLifetime)
	if err != nil {
		return keyPair{}, false, err
	}
	tmpl.KeyUsage = x509.KeyUsageDigitalSignature
	tmpl.ExtKeyUsage = spec.Usages
	tmpl.DNSNames = spec.DNSNames
	out, err := sign(tmpl, caCert, key, caKey)
	return out, err == nil, err
}

func leafIsGood(have keyPair, ca *x509.Certificate, spec leafSpec, now time.Time) bool {
	cert, _, err := parsePair(have)
	if err != nil || now.Add(leafRenewBefore).After(cert.NotAfter) || cert.CheckSignatureFrom(ca) != nil {
		return false
	}
	return cert.Subject.CommonName == spec.CommonName && slices.Equal(cert.DNSNames, spec.DNSNames) &&
		slices.Equal(cert.ExtKeyUsage, spec.Usages)
}

func certTemplate(commonName string, now time.Time, life time.Duration) (*x509.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	return &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    now.Add(-5 * time.Minute), // clocks differ a little between nodes
		NotAfter:     now.Add(life),
	}, nil
}

func sign(tmpl, parent *x509.Certificate, key *ecdsa.PrivateKey, signer crypto.Signer) (keyPair, error) {
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, key.Public(), signer)
	if err != nil {
		return keyPair{}, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return keyPair{}, err
	}
	return keyPair{
		Cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		Key:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}, nil
}

func parsePair(p keyPair) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, _ := pem.Decode(p.Cert)
	kb, _ := pem.Decode(p.Key)
	if cb == nil || kb == nil {
		return nil, nil, errors.New("the certificate or its key is not PEM")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParseECPrivateKey(kb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	if !key.PublicKey.Equal(cert.PublicKey) {
		return nil, nil, errors.New("the key does not belong to the certificate")
	}
	return cert, key, nil
}
