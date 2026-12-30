package bootserver

import (
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadsUseTheProxyAndThePrivateCA(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	client := &http.Client{Transport: downloads(dir)}
	get := func(url string) (string, error) {
		resp, err := client.Get(url)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}

	private := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "private") }))
	defer private.Close()
	if _, err := get(private.URL); err == nil {
		t.Error("a server with an unknown CA is believed")
	}
	// Written while the server runs: the next download knows it.
	write(extraCAFile, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: private.Certificate().Raw})))
	if got, err := get(private.URL); err != nil || got != "private" {
		t.Errorf("with the CA: %q %v", got, err)
	}

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "proxy for "+r.Host) }))
	defer proxy.Close()
	write(proxyFile, proxy.URL+"\n")
	if got, err := get("http://k4all.example/list"); err != nil || got != "proxy for k4all.example" {
		t.Errorf("through the proxy: %q %v", got, err)
	}
	write(noProxyFile, ".example")
	if got, _ := get("http://k4all.example/list"); got == "proxy for k4all.example" {
		t.Error("noProxy is not respected")
	}
	write(extraCAFile, "nonsense")
	if _, err := get(private.URL); err == nil {
		t.Error("a CA file without a certificate goes unnoticed")
	}
}
