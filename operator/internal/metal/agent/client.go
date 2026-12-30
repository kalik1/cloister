package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/kalik1/cloister/operator/internal/metal/enrol"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

var (
	errUnauthorized = errors.New("this machine must enrol again")
	// errRefused is an answer that will not change by asking again.
	errRefused = errors.New("refused")
	// errDamaged is a file that is not the one the boot server promised.
	errDamaged = errors.New("the file is not the one of the release")
)

const stallTimeout = time.Minute

// serverClient talks to the boot server. It believes the CA of the boot media and no other.
type serverClient struct {
	url  string
	http *http.Client
	ca   []byte
}

func newServerClient(c protocol.AgentConfig) (*serverClient, error) {
	if !strings.HasPrefix(c.URL, "https://") {
		return nil, fmt.Errorf("the boot server's address %q is not an https:// address", c.URL)
	}
	ca, err := os.ReadFile(c.CAFile)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, fmt.Errorf("%s holds no certificate", c.CAFile)
	}
	return &serverClient{url: c.URL, ca: ca, http: &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:     &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout: 15 * time.Second, IdleConnTimeout: time.Minute,
		},
		// The credential goes to the boot server and nowhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// localAddress is the address this machine reaches the boot server from, nil when nobody knows. A UDP "connection"
// sends nothing: the system only chooses the route, and with it the network card.
func (c *serverClient) localAddress() net.IP {
	u, err := url.Parse(c.url)
	if err != nil {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	conn, err := net.DialTimeout("udp", net.JoinHostPort(u.Hostname(), port), 5*time.Second)
	if err != nil {
		return nil
	}
	defer conn.Close()
	if a, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return a.IP
	}
	return nil
}

func (c *serverClient) post(ctx context.Context, path, bearer string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", bearer)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusOK {
		return json.Unmarshal(answer, out)
	}
	var said protocol.Error
	if json.Unmarshal(answer, &said) != nil || said.Error == "" {
		said.Error = "the boot server answered " + resp.Status
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return errUnauthorized
	case resp.StatusCode < 500:
		return fmt.Errorf("%w: %s", errRefused, said.Error)
	}
	return errors.New(said.Error)
}

// fetch writes a file of the boot server to path and checks it against its size and checksum. tick is called while it
// runs, at most every ten seconds.
func (c *serverClient) fetch(ctx context.Context, f protocol.InstallerFile, path string, tick func(percent int32)) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+f.Path, nil)
	if err != nil {
		return err
	}
	// The same trust as every request, without the time limit of a short answer.
	long := *c.http
	long.Timeout = 0
	resp, err := long.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("the boot server answered " + resp.Status)
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	// A connection that hangs without an error would hold the machine for the whole time limit.
	stall := time.AfterFunc(stallTimeout, cancel)
	defer stall.Stop()
	sum, last, got := sha256.New(), time.Now(), int64(0)
	buf := make([]byte, 1<<20)
	for {
		n, err := resp.Body.Read(buf)
		stall.Reset(stallTimeout)
		if got += int64(n); got > f.Size {
			return fmt.Errorf("%w: it is larger than %d bytes", errDamaged, f.Size)
		}
		sum.Write(buf[:n])
		if _, err := out.Write(buf[:n]); err != nil {
			return err
		}
		if time.Since(last) > 10*time.Second {
			last = time.Now()
			tick(int32(got * 100 / f.Size))
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if have := hex.EncodeToString(sum.Sum(nil)); got != f.Size || have != f.SHA256 {
		return fmt.Errorf("%w: SHA-256 %s, want %s", errDamaged, have, f.SHA256)
	}
	return out.Close()
}

func (a *agent) bearer() string { return enrol.Bearer(a.me.Host, a.me.Credential) }
