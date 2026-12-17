package imagecache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// upstream plays Fedora: it can cut the first answer short, and publish another sum than the file's.
type upstream struct {
	version string
	iso     []byte
	sum     string
	cut     int
	ranges  []string
	down    bool
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u.down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	if strings.HasSuffix(r.URL.Path, ".json") {
		fmt.Fprintf(w, `{"architectures":{"x86_64":{"artifacts":{"metal":{"release":%q,"formats":{"iso":{"disk":{"location":"http://%s/x.iso","sha256":%q}}}}}}}}`, u.version, r.Host, u.sum)
		return
	}
	u.ranges = append(u.ranges, r.Header.Get("Range"))
	if u.cut > 0 {
		w.Header().Set("Content-Length", fmt.Sprint(len(u.iso)))
		w.Write(u.iso[:u.cut])
		u.cut = 0
		panic(http.ErrAbortHandler)
	}
	http.ServeContent(w, r, "x.iso", time.Time{}, bytes.NewReader(u.iso))
}

func (u *upstream) publish(version string) {
	u.version, u.iso = version, bytes.Repeat([]byte(version), 100_000)
	sum := sha256.Sum256(u.iso)
	u.sum = hex.EncodeToString(sum[:])
}

func start(t *testing.T) (*upstream, *Cache) {
	up := &upstream{}
	up.publish("45.1.3")
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	return up, &Cache{Dir: t.TempDir(), Client: srv.Client(), StreamsURL: srv.URL + "/streams/"}
}

func TestEnsureGoesOnAfterACut(t *testing.T) {
	up, c := start(t)
	up.cut = 200_000
	var last int32
	if err := c.Ensure(context.Background(), "stable", "x86_64", func(p int32) { last = p }); err != nil {
		t.Fatal(err)
	}
	b, ok := c.Current("x86_64")
	if !ok || b.Version != "45.1.3" || b.Size != int64(len(up.iso)) || last != 100 {
		t.Errorf("got %+v, progress %d", b, last)
	}
	if len(up.ranges) != 2 || !strings.HasPrefix(up.ranges[1], "bytes=") || up.ranges[1] == "bytes=0-" {
		t.Errorf("the second request must ask for the rest only: %q", up.ranges)
	}
	if got, _ := os.ReadFile(b.Path); !bytes.Equal(got, up.iso) {
		t.Error("the file differs")
	}
}

func TestEnsureRefusesAnotherFile(t *testing.T) {
	up, c := start(t)
	up.sum = strings.Repeat("0", 64)
	if err := c.Ensure(context.Background(), "stable", "x86_64", func(int32) {}); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Errorf("error %v", err)
	}
	if _, ok := c.Current("x86_64"); ok {
		t.Error("a file with a wrong sum must not be served")
	}
	if left, _ := filepath.Glob(filepath.Join(c.Dir, "x86_64", "*")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestNewReleaseReplacesTheOld(t *testing.T) {
	up, c := start(t)
	ctx, quiet := context.Background(), func(int32) {}
	if err := c.Ensure(ctx, "stable", "x86_64", quiet); err != nil {
		t.Fatal(err)
	}
	up.publish("45.2.3")
	c.asked = nil // six hours later
	if err := c.Ensure(ctx, "stable", "x86_64", quiet); err != nil {
		t.Fatal(err)
	}
	if b, _ := c.Current("x86_64"); b.Version != "45.2.3" {
		t.Errorf("serves %s", b.Version)
	}
	if left, _ := filepath.Glob(filepath.Join(c.Dir, "x86_64", "*")); len(left) != 1 {
		t.Errorf("left %v", left)
	}

	// The server restarts while Fedora does not answer: what is on the volume goes on.
	up.down = true
	again := &Cache{Dir: c.Dir, Client: c.Client, StreamsURL: c.StreamsURL}
	if err := again.Ensure(ctx, "stable", "x86_64", quiet); err != nil {
		t.Fatal(err)
	}
	if b, ok := again.Current("x86_64"); !ok || b.Version != "45.2.3" {
		t.Errorf("got %+v", b)
	}
	if err := again.Ensure(ctx, "stable", "aarch64", quiet); err == nil {
		t.Error("nothing to serve and nobody to ask: that is an error")
	}
}
