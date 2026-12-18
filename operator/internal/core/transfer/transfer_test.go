package transfer

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// authority makes certificates for the tests.
type authority struct {
	t    *testing.T
	dir  string
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newAuthority(t *testing.T, name string) *authority {
	t.Helper()
	a := &authority{t: t, dir: t.TempDir()}
	a.cert, a.key = a.sign(name, nil, nil)
	return a
}

// sign writes <name>.crt and <name>.key, signed by parent, or by itself.
func (a *authority) sign(name string, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
	a.t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		a.t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, BasicConstraintsValid: true,
	}
	if parent == nil {
		tpl.IsCA, tpl.KeyUsage, parent, parentKey = true, x509.KeyUsageCertSign, tpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		a.t.Fatal(err)
	}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		a.t.Fatal(err)
	}
	for file, block := range map[string]*pem.Block{name + ".crt": {Type: "CERTIFICATE", Bytes: der}, name + ".key": {Type: "EC PRIVATE KEY", Bytes: raw}} {
		if err := os.WriteFile(filepath.Join(a.dir, file), pem.EncodeToMemory(block), 0o600); err != nil {
			a.t.Fatal(err)
		}
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		a.t.Fatal(err)
	}
	return cert, key
}

func (a *authority) files(name string) TLSFiles {
	a.sign(name, a.cert, a.key)
	return TLSFiles{CA: filepath.Join(a.dir, "ca.crt"), Cert: filepath.Join(a.dir, name+".crt"), Key: filepath.Join(a.dir, name+".key")}
}

func TestFetch(t *testing.T) {
	ours, theirs := newAuthority(t, "ca"), newAuthority(t, "ca")
	dir := t.TempDir()
	file := filepath.Join(dir, "etcd.db")
	if err := os.WriteFile(file, []byte("every Secret of a cluster"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, err := Sum(file)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ready := make(chan string, 1)
	go func() {
		if err := Serve(ctx, "127.0.0.1:0", file, ours.files("server"), ready); err != nil {
			t.Error(err)
		}
	}()
	addr := <-ready

	for name, c := range map[string]struct {
		tls  TLSFiles
		path string
		sum  string
		ok   bool
		// other: the answer is final, there is no second try.
		other bool
	}{
		"the file":              {ours.files("client"), Path, sum, true, false},
		"another checksum":      {ours.files("client"), Path, "00" + sum[2:], false, true},
		"a stranger":            {theirs.files("client"), Path, sum, false, false},
		"another file":          {ours.files("client"), "/etc/passwd", sum, false, false},
		"a path above the file": {ours.files("client"), "/../" + filepath.Base(file), sum, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "got.db")
			try, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
			defer cancel()
			err := Fetch(try, "https://"+addr+c.path, out, c.sum, c.tls, 100*time.Millisecond)
			if (err == nil) != c.ok || errors.Is(err, ErrOtherFile) != c.other {
				t.Fatalf("%v", err)
			}
			got, rerr := os.ReadFile(out)
			if c.ok && string(got) != "every Secret of a cluster" {
				t.Errorf("got %q, %v", got, rerr)
			}
			if !c.ok && rerr == nil {
				t.Error("a file was left behind: the next step would load it")
			}
			if left, _ := filepath.Glob(out + ".*"); len(left) > 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

func TestFetchWaitsForTheServer(t *testing.T) {
	a := newAuthority(t, "ca")
	file := filepath.Join(t.TempDir(), "etcd.db")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, _ := Sum(file)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	go func() {
		time.Sleep(300 * time.Millisecond)
		if err := Serve(ctx, addr, file, a.files("server"), nil); err != nil {
			t.Error(err)
		}
	}()
	out := filepath.Join(t.TempDir(), "got.db")
	if err := Fetch(ctx, "https://"+addr+Path, out, sum, a.files("client"), 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

func TestServeNeedsTheFile(t *testing.T) {
	a := newAuthority(t, "ca")
	if err := Serve(t.Context(), "127.0.0.1:0", filepath.Join(t.TempDir(), "none.db"), a.files("server"), nil); err == nil {
		t.Error("a file that is not there was offered")
	}
}
