package certs

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// trusted says whether the API server, with this caBundle, accepts the certificate that a pod serves now.
func trusted(t *testing.T, caBundle []byte, pod *Manager, now time.Time) error {
	t.Helper()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caBundle) {
		t.Fatal("the caBundle holds no certificate")
	}
	certPEM, keyPEM := pod.CurrentCertKeyContent()
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: testNames[0], CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	return err
}

// follower is a second pod on the same cluster, which does not hold the Lease.
func (e *env) follower() *Manager {
	return NewManager(Config{
		Client: e.client, Namespace: testNamespace, SecretName: testSecret, DNSNames: testNames,
		APIService: e.patcher, Clock: e.clock, IsLeader: func() bool { return false },
	})
}

// A new CA reaches the pods one by one, each when it reads the Secret. Until the last has it, the API server must
// trust both: with only the new one in the caBundle, every call that lands on a pod with the old certificate fails.
func TestAReplacedCAIsTrustedUntilEveryPodHasTheNewOne(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		// change makes the Lease holder (or the first pod that looks) write a new CA.
		change func(t *testing.T, e *env)
	}{
		{"the CA ends soon", func(t *testing.T, e *env) { e.clock.Step(48 * time.Hour) }},
		{"the Secret is damaged", func(t *testing.T, e *env) {
			s := e.secret(t)
			s.Data[KeyCACert] = []byte("garbage")
			if _, err := e.client.CoreV1().Secrets(testNamespace).Update(ctx, s, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
		}},
		{"the Secret is deleted", func(t *testing.T, e *env) {
			if err := e.client.CoreV1().Secrets(testNamespace).Delete(ctx, testSecret, metav1.DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A CA with 31 days left, and a serving certificate of yesterday.
			old, err := Generate(t0.Add(RenewBefore+24*time.Hour-CAValidity), testNames)
			if err != nil {
				t.Fatal(err)
			}
			if old, err = old.Renewed(t0.Add(-24*time.Hour), testNames); err != nil {
				t.Fatal(err)
			}
			e := newEnv(t, secretOf(old))
			e.leader = true
			other := e.follower()
			for _, pod := range []*Manager{e.m, other} {
				if err := pod.Reconcile(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(e.patcher.current, old.CACert) {
				t.Fatal("before the change the caBundle is not the CA alone")
			}

			tc.change(t, e)
			if err := e.m.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			fresh, err := Parse(e.secret(t).Data)
			if err != nil || bytes.Equal(fresh.CACert, old.CACert) {
				t.Fatalf("no new CA was written: %v", err)
			}
			now := e.clock.Now()
			if err := trusted(t, e.patcher.current, e.m, now); err != nil {
				t.Errorf("the pod with the new certificate is not trusted: %v", err)
			}
			if err := trusted(t, e.patcher.current, other, now); err != nil {
				t.Errorf("the pod that has not read the new Secret yet is not trusted: %v", err)
			}

			// The other pod reads the Secret; a pod that starts now finds both CAs in it and changes nothing.
			if err := other.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(other.CA(), fresh.CACert) || trusted(t, e.patcher.current, other, now) != nil {
				t.Error("the other pod did not take the new certificate")
			}
			patches := e.patcher.count()
			e.m.StartedLeading(ctx)
			if err := e.m.Reconcile(ctx); err != nil || e.patcher.count() != patches {
				t.Errorf("a new term changed the caBundle during the handover: %v", err)
			}

			// After the handover only the new CA is trusted.
			e.clock.Step(e.m.handover() + time.Second)
			if err := e.m.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(e.patcher.current, fresh.CACert) {
				t.Error("the old CA is still in the caBundle after the handover")
			}
		})
	}
}

func TestCABundle(t *testing.T) {
	old, b := mustGenerate(t, t0.Add(-time.Hour)), mustGenerate(t, t0)
	both := append(append([]byte{}, b.CACert...), old.CACert...)
	for _, tc := range []struct {
		name     string
		previous []byte
		after    time.Duration
		want     []byte
	}{
		{"a first CA", nil, 0, b.CACert},
		{"a replaced CA, at once", old.CACert, 0, both},
		{"a replaced CA, at the end of the handover", old.CACert, 10*time.Minute - time.Second, both},
		{"a replaced CA, after the handover", old.CACert, 10 * time.Minute, b.CACert},
		{"the same CA twice", b.CACert, 0, b.CACert},
	} {
		c := *b
		c.PreviousCA = tc.previous
		if got := c.CABundle(t0.Add(tc.after), 10*time.Minute); !bytes.Equal(got, tc.want) {
			t.Errorf("%s: the caBundle has %d bytes, wanted %d", tc.name, len(got), len(tc.want))
		}
	}
}

// What the Secret holds as the replaced CA goes into the APIService: anything but certificates would make the API
// server refuse the whole caBundle.
func TestParseKeepsOnlyCertificatesAsThePreviousCA(t *testing.T) {
	old, b := mustGenerate(t, t0.Add(-time.Hour)), mustGenerate(t, t0)
	for _, tc := range []struct {
		name     string
		previous []byte
		kept     bool
	}{
		{"a certificate", old.CACert, true},
		{"two certificates", append(append([]byte{}, old.CACert...), b.CACert...), true},
		{"nothing", nil, false},
		{"text", []byte("garbage"), false},
		{"a key", old.CAKey, false},
		{"a certificate and text", append(append([]byte{}, old.CACert...), "garbage"...), false},
	} {
		data := b.Data()
		data[KeyPreviousCA] = tc.previous
		got, err := Parse(data)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if (got.PreviousCA != nil) != tc.kept {
			t.Errorf("%s: kept %v", tc.name, got.PreviousCA != nil)
		}
		if _, there := got.Data()[KeyPreviousCA]; there != tc.kept {
			t.Errorf("%s: written back %v", tc.name, there)
		}
	}
}
