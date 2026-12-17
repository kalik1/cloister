package agent

import (
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

func newOfflineClient() *http.Client { return &http.Client{Timeout: time.Second} }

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
