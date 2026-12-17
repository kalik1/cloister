// Package imagecache keeps the Fedora CoreOS live ISO the boot media are made of: one per architecture, checked
// against Fedora's SHA-256 before its first use, replaced when the stream has a newer one.
package imagecache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	askAgainAfter = 6 * time.Hour
	stallTimeout  = time.Minute
	partSuffix    = ".part"
	isoSuffix     = ".iso"
)

// Base is an ISO ready to be customized.
type Base struct {
	Version string
	Path    string
	Size    int64
	SHA256  string
}

// Cache is a directory on the boot server's volume.
type Cache struct {
	Dir    string
	Client *http.Client
	// StreamsURL is Fedora's, or a mirror's, with a slash at the end.
	StreamsURL string

	mu      sync.Mutex
	current map[string]Base
	asked   map[string]askedRelease
}

type askedRelease struct {
	stream  string
	release Release
	at      time.Time
}

// Current is the ISO of an architecture that can be served now.
func (c *Cache) Current(arch string) (Base, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.current[arch]
	return b, ok
}

// Ensure brings the stream's current ISO for arch into the cache. While a newer one downloads, or cannot be had,
// Current goes on with the one before. progress gets the percentage of a running download.
func (c *Cache) Ensure(ctx context.Context, stream, arch string, progress func(int32)) error {
	release, err := c.release(ctx, stream, arch)
	if err != nil {
		if _, ok := c.Current(arch); ok {
			return nil // what is here still works; ask again later
		}
		if c.adoptAny(arch) {
			return nil
		}
		return err
	}
	if have, ok := c.Current(arch); ok && have.Version == release.Version {
		return nil
	}
	dir := filepath.Join(c.Dir, arch)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("the boot server's volume: %w", err)
	}
	path := filepath.Join(dir, release.Version+isoSuffix)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := c.download(ctx, release, path+partSuffix, progress); err != nil {
			return err
		}
		// The sum covers the whole file, with what an earlier run left of it.
		if err := checkSum(path+partSuffix, release.SHA256); err != nil {
			os.Remove(path + partSuffix)
			return err
		}
		if err := os.Rename(path+partSuffix, path); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if err := checkSum(path, release.SHA256); err != nil {
		os.Remove(path)
		return err
	}
	if err := c.adopt(arch, path, release.Version, release.SHA256); err != nil {
		return err
	}
	return removeOthers(dir, filepath.Base(path))
}

func (c *Cache) release(ctx context.Context, stream, arch string) (Release, error) {
	c.mu.Lock()
	known, ok := c.asked[arch]
	c.mu.Unlock()
	if ok && known.stream == stream && time.Since(known.at) < askAgainAfter {
		return known.release, nil
	}
	r, err := fetchRelease(ctx, c.Client, c.StreamsURL, stream, arch)
	if err != nil {
		return Release{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.asked == nil {
		c.asked = map[string]askedRelease{}
	}
	c.asked[arch] = askedRelease{stream: stream, release: r, at: time.Now()}
	return r, nil
}

// adoptAny goes on with an ISO of an earlier run when Fedora cannot be asked. Only a checked file ever gets the
// name without .part.
func (c *Cache) adoptAny(arch string) bool {
	found, _ := filepath.Glob(filepath.Join(c.Dir, arch, "*"+isoSuffix))
	for _, path := range found {
		sum, err := sumOf(path)
		if err == nil && c.adopt(arch, path, strings.TrimSuffix(filepath.Base(path), isoSuffix), sum) == nil {
			return true
		}
	}
	return false
}

func (c *Cache) adopt(arch, path, version, sum string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current == nil {
		c.current = map[string]Base{}
	}
	c.current[arch] = Base{Version: version, Path: path, Size: st.Size(), SHA256: sum}
	return nil
}

// removeOthers deletes older ISOs and their remains. Downloads that run go on: they hold the file open.
func removeOthers(dir, keep string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() != keep && e.Type().IsRegular() {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkSum(path, want string) error {
	got, err := sumOf(path)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("the downloaded Fedora CoreOS ISO is not the one Fedora published (SHA-256 %s, want %s); it is downloaded again", got, want)
	}
	return nil
}

func sumOf(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
