// Package transfer moves one file between two pods of a hosted cluster's control plane: a snapshot of its etcd, which
// holds every Secret of that cluster. Both sides show a certificate of the cluster's etcd, and the receiver checks the
// file against a checksum it was told, so that every etcd member starts from the same bytes.
package transfer

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

// Path is where the file is served.
const Path = "/snapshot.db"

// TLSFiles are the PEM files of one side.
type TLSFiles struct {
	// CA signs the other side's certificate.
	CA, Cert, Key string
}

func (t TLSFiles) load() (tls.Certificate, *x509.CertPool, error) {
	pair, err := tls.LoadX509KeyPair(t.Cert, t.Key)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("read the certificate %s and its key: %w", t.Cert, err)
	}
	raw, err := os.ReadFile(t.CA)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(raw) {
		return tls.Certificate{}, nil, fmt.Errorf("%s holds no certificate", t.CA)
	}
	return pair, pool, nil
}

// Sum is the SHA-256 of a file, in hexadecimal.
func Sum(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("read %s: %w", file, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Serve offers the file at Path until ctx ends, to clients whose certificate the CA signed. ready, if not nil, gets
// the address once the port is open.
func Serve(ctx context.Context, addr, file string, t TLSFiles, ready chan<- string) error {
	if _, err := os.Stat(file); err != nil {
		return err
	}
	pair, pool, err := t.load()
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Path, func(w http.ResponseWriter, r *http.Request) {
		f, err := os.Open(file)
		if err != nil {
			http.Error(w, "the file cannot be read", http.StatusInternalServerError)
			return
		}
		defer f.Close()
		// ServeContent answers a request for the rest of a file, which a fetch that was cut off does not need but may send.
		http.ServeContent(w, r, "", time.Time{}, f)
	})
	srv := &http.Server{
		Handler: mux, ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{pair}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: tls.VersionTLS13},
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	if ready != nil {
		ready <- ln.Addr().String()
	}
	stopped := make(chan error, 1)
	go func() { stopped <- srv.ServeTLS(ln, "", "") }()
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
		end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(end)
	}
}

// ErrOtherFile says that what arrived is not the file that was asked for. Asking again does not help.
var ErrOtherFile = errors.New("the checksum is not the expected one")

// Fetch gets the file from url into out and checks it against sum. It tries again while the server does not answer,
// until ctx ends. out exists only when the checksum was right.
func Fetch(ctx context.Context, url, out, sum string, t TLSFiles, pause time.Duration) error {
	pair, pool, err := t.load()
	if err != nil {
		return err
	}
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig:       &tls.Config{Certificates: []tls.Certificate{pair}, RootCAs: pool, MinVersion: tls.VersionTLS13},
		ResponseHeaderTimeout: 30 * time.Second,
	}}
	for {
		err := fetchOnce(ctx, client, url, out, sum)
		if err == nil || errors.Is(err, ErrOtherFile) {
			return err
		}
		fmt.Fprintf(os.Stderr, "fetch %s: %v; trying again in %s\n", url, err, pause)
		select {
		case <-ctx.Done():
			return fmt.Errorf("fetch %s: %w", url, err)
		case <-time.After(pause):
		}
	}
}

func fetchOnce(ctx context.Context, client *http.Client, url, out, sum string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	part := out + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(part)
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("%w: got %s, expected %s", ErrOtherFile, got, sum)
	}
	return os.Rename(part, out)
}
