package bootserver

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// Files of Options.DownloadsDir, each optional: how the boot server reaches the internet. They are read for every
// download, so a change needs no restart.
const (
	proxyFile   = "httpsProxy"
	noProxyFile = "noProxy"
	extraCAFile = "ca.crt"
)

// downloadClient reaches the internet through the proxy of dir and trusts its CA beside the system's. Without those
// files the environment decides, as for every program.
func downloadClient(dir string) (*http.Client, error) {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = time.Minute
	read := func(name string) (string, error) {
		if dir == "" {
			return "", nil
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return strings.TrimSpace(string(b)), err
	}
	proxy, err := read(proxyFile)
	if err != nil {
		return nil, err
	}
	if proxy != "" {
		without, err := read(noProxyFile)
		if err != nil {
			return nil, err
		}
		choose := (&httpproxy.Config{HTTPProxy: proxy, HTTPSProxy: proxy, NoProxy: without}).ProxyFunc()
		t.Proxy = func(r *http.Request) (*url.URL, error) { return choose(r.URL) }
	}
	ca, err := read(extraCAFile)
	if err != nil {
		return nil, err
	}
	if ca != "" {
		roots, err := x509.SystemCertPool()
		if err != nil {
			return nil, err
		}
		if !roots.AppendCertsFromPEM([]byte(ca)) {
			return nil, fmt.Errorf("%s holds no certificate", filepath.Join(dir, extraCAFile))
		}
		t.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: t}, nil
}

// downloads is an http.RoundTripper that reads those files for each request.
type downloads string

func (d downloads) RoundTrip(r *http.Request) (*http.Response, error) {
	c, err := downloadClient(string(d))
	if err != nil {
		return nil, err
	}
	// One request, one transport: without this its connection would stay open for nobody.
	r = r.Clone(r.Context())
	r.Close = true
	return c.Transport.RoundTrip(r)
}
