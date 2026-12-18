package agent

import (
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

func newOfflineClient() *http.Client { return &http.Client{Timeout: time.Second} }

// The card that reaches the boot server is the one with the address the system would send from.
func TestUplink(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	local := (&serverClient{url: srv.URL}).localAddress()
	if local == nil || !local.IsLoopback() {
		t.Fatalf("the address towards a server on this machine: %v", local)
	}
	if got := (&serverClient{url: "https://no host/"}).localAddress(); got != nil {
		t.Errorf("an address that is none gave %v", got)
	}
	card := func(addresses ...string) []net.Addr {
		var out []net.Addr
		for _, a := range addresses {
			_, n, err := net.ParseCIDR(a)
			if err != nil {
				t.Fatal(err)
			}
			n.IP = net.ParseIP(strings.Split(a, "/")[0])
			out = append(out, n)
		}
		return out
	}
	for name, c := range map[string]struct {
		addresses []net.Addr
		local     net.IP
		want      bool
	}{
		"the card with the address":    {card("192.0.2.7/24", "fe80::1/64"), net.ParseIP("192.0.2.7"), true},
		"another card of that network": {card("192.0.2.8/24"), net.ParseIP("192.0.2.7"), false},
		"a card without addresses":     {nil, net.ParseIP("192.0.2.7"), false},
		"nobody knows the address":     {card("192.0.2.7/24"), nil, false},
		"IPv6":                         {card("2001:db8::7/64"), net.ParseIP("2001:db8::7"), true},
	} {
		if got := holds(c.addresses, c.local); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestClientBelievesOnlyItsCA(t *testing.T) {
	asked := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		switch r.URL.Path {
		case "/moved":
			http.Redirect(w, r, "/ok", http.StatusTemporaryRedirect)
		case "/denied":
			http.Error(w, `{"error":"x"}`, http.StatusUnauthorized)
		case "/refused":
			http.Error(w, `{"error":"no"}`, http.StatusConflict)
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	save := func(cert []byte) string {
		p := filepath.Join(t.TempDir(), "ca.crt")
		if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good, err := newServerClient(protocol.AgentConfig{URL: srv.URL, CAFile: save(srv.Certificate().Raw)})
	if err != nil {
		t.Fatal(err)
	}
	var out struct{}
	if err := good.post(t.Context(), "/ok", "", struct{}{}, &out); err != nil {
		t.Error(err)
	}
	if err := good.post(t.Context(), "/denied", "", struct{}{}, &out); !errors.Is(err, errUnauthorized) {
		t.Errorf("got %v", err)
	}
	if err := good.post(t.Context(), "/refused", "", struct{}{}, &out); !errors.Is(err, errRefused) {
		t.Errorf("got %v", err)
	}
	asked = 0
	if err := good.post(t.Context(), "/moved", "Bearer x:y", struct{}{}, &out); err == nil || asked != 1 {
		t.Errorf("the credential followed a redirect (%v, %d requests)", err, asked)
	}

	// A client with the system's CAs, or another one, must not talk to it.
	asked = 0
	other := *good
	other.http = newOfflineClient()
	if err := other.post(t.Context(), "/ok", "", struct{}{}, &out); err == nil || asked != 0 {
		t.Errorf("an unknown CA was believed (%v)", err)
	}
	if _, err := newServerClient(protocol.AgentConfig{URL: "http://x", CAFile: save(srv.Certificate().Raw)}); err == nil {
		t.Error("plain HTTP must be refused")
	}
}
