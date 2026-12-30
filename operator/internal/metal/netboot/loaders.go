package netboot

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/kalik1/cloister/operator/internal/metal/imagecache"
)

// Release is the archive with the loaders, and the files that are taken out of it.
type Release struct {
	Version string
	URL     string
	Size    int64
	SHA256  string
	Loaders []Loader
}

// Loader is a file that firmware starts.
type Loader struct {
	Architecture, Name string
	// Place is where it lies in the archive.
	Place  string
	Size   int64
	SHA256 string
}

// Pinned is iPXE as its makers publish it. The files for UEFI have the signatures that Secure Boot asks for:
// Microsoft's on the shim, and iPXE's own, which the shim knows, on ipxe.efi. Nobody can build these again, so they
// are taken as they are. The boot server fetches them itself; neither the repository nor the image has a copy.
//
// iPXE is free software under the GPL, version 2 or later, with parts under other licences that fit it; its shim is
// under the BSD licence with two clauses. The source is in the same release, and in github.com/ipxe/shim.
//
// A newer version: change everything here at once, and run the tests with CLOISTER_TEST_IPXE=<the archive>.
var Pinned = Release{
	Version: "2.0.0",
	URL:     "https://github.com/ipxe/ipxe/releases/download/v2.0.0/ipxeboot.tar.gz",
	Size:    12002760,
	SHA256:  "01a526d4cc791fc30362259c609d6c506cc64a7bdff51b9a5eb788354e17eee1",
	Loaders: []Loader{
		{x86, Shim, "ipxeboot/x86_64-sb/shimx64.efi", 1038920, "83ad71c7d4f2cf328b75b653d09bf3bea5f29bee2e67ca058f37d83c07133885"},
		{x86, UEFI, "ipxeboot/x86_64-sb/ipxe.efi", 397160, "6558e37887516b246d6a97122e8d18bedfe4197b7ba7f67bf1bf102a16678d33"},
		{x86, BIOS, "ipxeboot/x86_64/undionly.kpxe", 79446, "4186562d21ff54e970d905751c9f36d628e73a51a94afe4a6a42f925b0df448c"},
		{arm, Shim, "ipxeboot/arm64-sb/shimaa64.efi", 1050192, "8c13ca9078279c4012dc26dbd095bbebd54553db88af0b67a76b1641cf7b1a87"},
		{arm, UEFI, "ipxeboot/arm64-sb/ipxe.efi", 438120, "01b2438e6dc354c343590c308f1d4f000bc098be4d2237540432023abdbddcb8"},
	},
}

const archiveFile = "ipxeboot.tar.gz"

// Store keeps the loaders on the boot server's volume, under <Dir>/netboot/<version>/<architecture>.
type Store struct {
	Dir    string
	Client *http.Client
	// Release is Pinned, but for tests.
	Release Release

	mu    sync.Mutex
	ready bool
}

// Open opens a loader. It returns os.ErrNotExist until Ensure has brought all of them.
func (s *Store) Open(architecture, name string) (*os.File, Loader, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.Release.Loaders {
		if s.ready && l.Architecture == architecture && l.Name == name {
			f, err := os.Open(s.path(l))
			return f, l, err
		}
	}
	return nil, Loader{}, os.ErrNotExist
}

// Ready tells whether the loaders can be served.
func (s *Store) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready
}

func (s *Store) root() string { return filepath.Join(s.Dir, "netboot") }

func (s *Store) path(l Loader) string {
	return filepath.Join(s.root(), s.Release.Version, l.Architecture, l.Name)
}

// Ensure brings the loaders onto the volume. Only files with the pinned checksums are ever served, also after a
// restart.
func (s *Store) Ensure(ctx context.Context) error {
	if s.Ready() {
		return nil
	}
	if s.check() != nil {
		if err := s.fetch(ctx); err != nil {
			return fmt.Errorf("the files of iPXE %s: %w", s.Release.Version, err)
		}
	}
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	return s.removeOthers()
}

func (s *Store) check() error {
	for _, l := range s.Release.Loaders {
		b, err := os.ReadFile(s.path(l))
		if err != nil {
			return err
		}
		if err := l.is(b); err != nil {
			return err
		}
	}
	return nil
}

func (l Loader) is(b []byte) error {
	if got := sumOf(b); got != l.SHA256 {
		return fmt.Errorf("%s has the SHA-256 %s, and not the pinned %s", l.Place, got, l.SHA256)
	}
	return nil
}

func sumOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s *Store) fetch(ctx context.Context) error {
	if err := os.MkdirAll(s.root(), 0o755); err != nil {
		return err
	}
	archive := filepath.Join(s.root(), archiveFile)
	for {
		got, err := imagecache.Fetch(ctx, s.Client, s.Release.URL, archive, s.Release.Size, func(int32) {})
		if err == nil {
			break
		}
		if errors.Is(err, imagecache.ErrTooLarge) {
			os.Remove(archive)
		}
		if got == 0 || ctx.Err() != nil {
			return err
		}
	}
	// Good or bad, it is not needed a second time.
	defer os.Remove(archive)
	b, err := os.ReadFile(archive)
	if err != nil {
		return err
	}
	if got := sumOf(b); got != s.Release.SHA256 {
		return fmt.Errorf("%s has the SHA-256 %s, and not the pinned %s", s.Release.URL, got, s.Release.SHA256)
	}
	return s.unpack(archive)
}

func (s *Store) unpack(archive string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	missing := map[string]Loader{}
	for _, l := range s.Release.Loaders {
		missing[l.Place] = l
	}
	for t := tar.NewReader(z); len(missing) > 0; {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("the archive lacks %d of the files", len(missing))
		}
		if err != nil {
			return err
		}
		l, ok := missing[h.Name]
		if !ok || h.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(t, l.Size+1))
		if err != nil {
			return err
		}
		if err := l.is(b); err != nil {
			return err
		}
		if err := write(s.path(l), b); err != nil {
			return err
		}
		delete(missing, h.Name)
	}
	return nil
}

// write leaves a file under its name only when all of it is there.
func write(to string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(to+".part", b, 0o644); err != nil {
		return err
	}
	return os.Rename(to+".part", to)
}

// removeOthers takes the files of another version of iPXE away.
func (s *Store) removeOthers() error {
	entries, err := os.ReadDir(s.root())
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() != s.Release.Version {
			if err := os.RemoveAll(filepath.Join(s.root(), e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
