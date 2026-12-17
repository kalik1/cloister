package core

import (
	"bytes"
	"crypto/x509"
	"testing"
	"time"
)

func TestCertificatesRenewInTime(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ca, made, err := ensureCA(keyPair{}, "etcd", start)
	if err != nil || !made {
		t.Fatalf("new CA: made %v, %v", made, err)
	}
	spec := leafSpec{CommonName: "server", DNSNames: []string{"a.example"}, Usages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leaf, made, err := ensureLeaf(keyPair{}, ca, spec, start)
	if err != nil || !made {
		t.Fatalf("new leaf: made %v, %v", made, err)
	}
	for _, c := range []struct {
		name string
		at   time.Time
		spec leafSpec
		made bool
	}{
		{"next day", start.Add(24 * time.Hour), spec, false},
		{"near its end", start.Add(leafLifetime - leafRenewBefore + time.Hour), spec, true},
		{"another name", start, leafSpec{CommonName: "server", DNSNames: []string{"b.example"}, Usages: spec.Usages}, true},
	} {
		if _, made, err := ensureLeaf(leaf, ca, c.spec, c.at); err != nil || made != c.made {
			t.Errorf("%s: made %v, %v", c.name, made, err)
		}
	}

	renewed, made, err := ensureCA(ca, "etcd", start.Add(caLifetime-caRenewBefore+time.Hour))
	if err != nil || !made {
		t.Fatalf("CA near its end: made %v, %v", made, err)
	}
	if !bytes.Equal(renewed.Key, ca.Key) {
		t.Error("the CA got a new key: every certificate it signed would stop working")
	}
	old, _, _ := parsePair(leaf)
	fresh, _, _ := parsePair(renewed)
	if err := old.CheckSignatureFrom(fresh); err != nil {
		t.Errorf("a certificate of the old CA does not work with the renewed one: %v", err)
	}
}

func TestBrokenCAIsNotReplaced(t *testing.T) {
	if _, made, err := ensureCA(keyPair{Cert: []byte("x"), Key: []byte("y")}, "etcd", time.Now()); err == nil || made {
		t.Errorf("made %v, %v: a new CA would cut the API server off from its data", made, err)
	}
}
