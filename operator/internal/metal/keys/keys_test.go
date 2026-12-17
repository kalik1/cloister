package keys

import (
	"bytes"
	"context"
	"crypto/x509"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestKeysStayTheSame(t *testing.T) {
	ctx := context.Background()
	s := &Store{Client: fake.NewClientBuilder().Build(), Namespace: "cloister-system"}
	first, err := s.SigningKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.SigningKey(ctx)
	if err != nil || !bytes.Equal(first, again) {
		t.Errorf("the key changed, or %v", err)
	}
	other, err := s.EnrolmentKey(ctx)
	if err != nil || bytes.Equal(first, other) {
		t.Errorf("the gateway's key must not make enrolment tokens (%v)", err)
	}
}

func TestCertificateRotation(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	s := &Store{Client: fake.NewClientBuilder().Build(), Namespace: "cloister-system"}
	hosts := []string{"192.0.2.1", "boot.example"}

	first, err := s.Certificate(ctx, hosts, now)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := s.CA(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca)
	for _, h := range hosts {
		if _, err := first.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: h, CurrentTime: now}); err != nil {
			t.Errorf("%s: %v", h, err)
		}
	}

	for _, c := range []struct {
		name      string
		hosts     []string
		at        time.Time
		same      bool
		newCAWant bool
	}{
		{"next day", hosts, now.Add(24 * time.Hour), true, false},
		{"fewer hosts need no new one", hosts[:1], now, true, false},
		{"another address", []string{"192.0.2.9"}, now, false, false},
		{"after 61 days", []string{"192.0.2.9"}, now.Add(61 * 24 * time.Hour), false, false},
		{"after 9 years, with a new CA", []string{"192.0.2.9"}, now.Add(9*365*24*time.Hour + time.Hour), false, true},
	} {
		got, err := s.Certificate(ctx, c.hosts, c.at)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if same := bytes.Equal(got.Certificate[0], first.Certificate[0]); same != c.same {
			t.Errorf("%s: same certificate = %v", c.name, same)
		}
		nowCA, err := s.CA(ctx, c.at)
		if err != nil {
			t.Fatal(err)
		}
		if changed := !bytes.Equal(nowCA, ca); changed != c.newCAWant {
			t.Errorf("%s: CA changed = %v", c.name, changed)
		}
		first = got
	}
	if _, err := (&Store{Client: fake.NewClientBuilder().Build()}).Certificate(ctx, nil, now); err == nil {
		t.Error("a certificate for nobody must be refused")
	}
}
