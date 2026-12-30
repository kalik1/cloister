// Package installerfiles keeps the files of k4all's installer on the boot server's volume: those of one release for
// each architecture, as long as machines are installed with them, and after that until another release is asked for.
// What counts is the checksum of the release's list, which comes with the approval of a machine. The list has the
// checksums of the files, so neither the server they come from nor the way is trusted.
package installerfiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/imagecache"
)

// Places of the installer's files, as in the ISO of k4all.
const (
	Kernel  = "images/pxeboot/vmlinuz"
	Initrd  = "images/pxeboot/initrd.img"
	Stage2  = "images/install.img"
	Updates = "images/k4all_updates.img"

	folder   = "installer"
	listFile = "installer-files.json"
	part     = ".part"
	schema   = 1

	maxList  = 1 << 20
	maxFiles = 16
	maxBytes = 4 << 30
	// spare stays free on the volume: the boot server must be able to write beside it.
	spare = 64 << 20
)

// File is one file of the list.
type File struct {
	Name         string `json:"name"`
	Architecture string `json:"architecture"`
	Path         string `json:"path"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
}

// Set is the installer of one release for one architecture, complete and checked.
type Set struct {
	Release string
	files   map[string]File
	dir     string
}

// File is a file by its place in the ISO.
func (s Set) File(place string) (File, bool) {
	f, ok := s.files[place]
	return f, ok
}

// Open opens a file by its place in the ISO. Only places of the list exist.
func (s Set) Open(place string) (*os.File, error) {
	f, ok := s.files[place]
	if !ok {
		return nil, os.ErrNotExist
	}
	return os.Open(filepath.Join(s.dir, f.Name))
}

// Key names a set: an architecture in Fedora's spelling, and the list's checksum.
type Key struct{ Architecture, List string }

// KeyOf is the set an approval needs for a machine.
func KeyOf(source k4allv1.InstallerSource, architecture string) Key {
	return Key{Architecture: architecture, List: source.ListSHA256}
}

// Store is the part of the volume with the installers.
type Store struct {
	Dir    string
	Client *http.Client
	// Free tells how much room a folder's volume has. Nil: asks the system.
	Free func(dir string) (int64, error)

	mu    sync.Mutex
	ready map[Key]Set
}

// Ready is a complete set that can be served now.
func (s *Store) Ready(k Key) (Set, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set, ok := s.ready[k]
	return set, ok
}

// Ensure brings a set onto the volume. used are the sets that other machines need: everything else may go when the
// room is short, and goes when the set is complete. progress gets the percentage of the whole.
func (s *Store) Ensure(ctx context.Context, source k4allv1.InstallerSource, architecture string, used map[Key]bool, progress func(int32)) error {
	k := KeyOf(source, architecture)
	if _, ok := s.Ready(k); ok {
		return nil
	}
	if (architecture != "x86_64" && architecture != "aarch64") || !checksum.MatchString(k.List) {
		return errors.New("the installer's list has no valid checksum or architecture")
	}
	dir := s.dir(k)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("the boot server's volume: %w", err)
	}
	files, err := list(ctx, s.Client, source, architecture, filepath.Join(dir, listFile))
	if err != nil {
		return err
	}
	keep := map[Key]bool{k: true}
	for u := range used {
		keep[u] = true
	}
	if err := s.makeRoom(dir, files, keep); err != nil {
		return err
	}
	if err := fetchAll(ctx, s.Client, source.ListURL, dir, files, progress); err != nil {
		return err
	}
	s.mu.Lock()
	if s.ready == nil {
		s.ready = map[Key]Set{}
	}
	s.ready[k] = Set{Release: source.Release, files: files, dir: dir}
	s.mu.Unlock()
	return s.prune(keep, false)
}

func (s *Store) dir(k Key) string { return filepath.Join(s.Dir, folder, k.Architecture, k.List) }

var (
	checksum = regexp.MustCompile(`^[0-9a-f]{64}$`)
	fileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,200}$`)
	place    = regexp.MustCompile(`^images(/[A-Za-z0-9][A-Za-z0-9._-]{0,100}){1,2}$`)
)

// list reads the release's list, from the volume when it is there.
func list(ctx context.Context, client *http.Client, source k4allv1.InstallerSource, architecture, at string) (map[string]File, error) {
	raw, err := os.ReadFile(at)
	if err != nil || sumOf(raw) != source.ListSHA256 {
		if raw, err = get(ctx, client, source.ListURL); err != nil {
			return nil, fmt.Errorf("fetch the list of the installer's files: %w", err)
		}
		if got := sumOf(raw); got != source.ListSHA256 {
			return nil, fmt.Errorf("the list at %s is not the approved one (SHA-256 %s, want %s)", source.ListURL, got, source.ListSHA256)
		}
		if err := os.WriteFile(at, raw, 0o644); err != nil {
			return nil, full(err)
		}
	}
	var doc struct {
		Schema  int    `json:"schema"`
		Release string `json:"release"`
		Files   []File `json:"files"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("read the list at %s: %w", source.ListURL, err)
	}
	if doc.Schema != schema {
		return nil, fmt.Errorf("the list at %s has the format %d, and this Cloister reads %d: update Cloister", source.ListURL, doc.Schema, schema)
	}
	if doc.Release != source.Release {
		return nil, fmt.Errorf("the list at %s is of the release %s and not of %s", source.ListURL, doc.Release, source.Release)
	}
	files, names := map[string]File{}, map[string]bool{listFile: true}
	for _, f := range doc.Files {
		if f.Architecture != architecture {
			continue
		}
		// The name and the place become file names and addresses: they must be nothing more.
		if !fileName.MatchString(f.Name) || !place.MatchString(f.Path) || !checksum.MatchString(f.SHA256) || f.Size <= 0 || f.Size > maxBytes ||
			names[f.Name] || files[f.Path].Name != "" || len(files) == maxFiles {
			return nil, fmt.Errorf("the list at %s has an entry that is not valid", source.ListURL)
		}
		files[f.Path], names[f.Name] = f, true
	}
	for _, need := range []string{Kernel, Initrd, Stage2} {
		if _, ok := files[need]; !ok {
			return nil, fmt.Errorf("the release %s has no %s for %s", source.Release, need, architecture)
		}
	}
	return files, nil
}

func get(ctx context.Context, client *http.Client, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", address, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxList))
}

// makeRoom checks the room for what is missing, and removes what nobody uses when it is short.
func (s *Store) makeRoom(dir string, files map[string]File, keep map[Key]bool) error {
	var missing int64
	for _, f := range files {
		have := int64(0)
		for _, name := range []string{f.Name, f.Name + part} {
			if st, err := os.Stat(filepath.Join(dir, name)); err == nil {
				have = st.Size()
			}
		}
		missing += max(f.Size-have, 0)
	}
	free := s.Free
	if free == nil {
		free = freeOn
	}
	room, err := free(dir)
	if err == nil && missing > 0 && room < missing+spare {
		if err := s.prune(keep, true); err != nil {
			return err
		}
		room, err = free(dir)
	}
	if err != nil {
		return fmt.Errorf("the boot server's volume: %w", err)
	}
	if missing > 0 && room < missing+spare {
		return fmt.Errorf("the boot server's volume has %d MiB free, and the installer of k4all needs %d MiB more: make the volume bigger",
			room>>20, (missing+spare-room+1<<20-1)>>20)
	}
	return nil
}

func freeOn(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

func fetchAll(ctx context.Context, client *http.Client, listURL, dir string, files map[string]File, progress func(int32)) error {
	base, err := url.Parse(listURL)
	if err != nil {
		return err
	}
	var total, done int64
	for _, f := range files {
		total += f.Size
	}
	for _, f := range files {
		at := *base
		at.Path, at.RawPath = path.Join(path.Dir(base.Path), f.Name), ""
		err := fetchOne(ctx, client, at.String(), filepath.Join(dir, f.Name), f, func(p int32) {
			progress(int32((done + f.Size*int64(p)/100) * 100 / total))
		})
		if err != nil {
			return err
		}
		done += f.Size
	}
	return nil
}

// fetchOne leaves a file under its name only when its checksum is right. A file of an earlier run is checked again.
func fetchOne(ctx context.Context, client *http.Client, address, to string, f File, progress func(int32)) error {
	if _, err := os.Stat(to); err == nil {
		if check(to, f) == nil {
			return nil
		}
		if err := os.Remove(to); err != nil {
			return err
		}
	}
	for {
		got, err := imagecache.Fetch(ctx, client, address, to+part, f.Size, progress)
		if err == nil {
			break
		}
		if errors.Is(err, syscall.ENOSPC) {
			return full(err)
		}
		if errors.Is(err, imagecache.ErrTooLarge) {
			os.Remove(to + part)
		}
		if got == 0 || ctx.Err() != nil {
			return fmt.Errorf("download %s: %w", f.Name, err)
		}
	}
	if err := check(to+part, f); err != nil {
		os.Remove(to + part)
		return err
	}
	return os.Rename(to+part, to)
}

func full(err error) error {
	if errors.Is(err, syscall.ENOSPC) {
		return fmt.Errorf("the boot server's volume is full: make it bigger: %w", err)
	}
	return err
}

func check(file string, want File) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); n != want.Size || got != want.SHA256 {
		return fmt.Errorf("the downloaded %s is not the one of the release (%d bytes, SHA-256 %s; want %d, %s)", want.Name, n, got, want.Size, want.SHA256)
	}
	return nil
}

func sumOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// prune removes the sets that are not to be kept. Of an architecture that nobody asks for now the last set stays for
// the next machine, unless the room is short (all). Downloads that run go on: they hold the file open.
func (s *Store) prune(keep map[Key]bool, all bool) error {
	architectures, err := os.ReadDir(filepath.Join(s.Dir, folder))
	if err != nil {
		return err
	}
	for _, a := range architectures {
		sets, err := os.ReadDir(filepath.Join(s.Dir, folder, a.Name()))
		if err != nil {
			return err
		}
		for _, d := range sets {
			k := Key{Architecture: a.Name(), List: d.Name()}
			if keep[k] || !all && !hasArchitecture(keep, k.Architecture) {
				continue
			}
			s.mu.Lock()
			delete(s.ready, k)
			s.mu.Unlock()
			if err := os.RemoveAll(s.dir(k)); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasArchitecture(keep map[Key]bool, architecture string) bool {
	for k := range keep {
		if k.Architecture == architecture {
			return true
		}
	}
	return false
}
