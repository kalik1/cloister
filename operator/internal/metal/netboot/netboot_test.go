package netboot

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const folder = "http://192.0.2.10:30080/pxe/rack-a/1799000000-AAAAAAAAAAAAAAAAAAAAAA/"

func TestFileOfEachFirmware(t *testing.T) {
	for _, c := range []struct {
		architecture string
		number       int
		file         string
		http         bool
	}{
		{"x86_64", 0, "undionly.kpxe", false},
		{"x86_64", 7, "ipxe-shim.efi", false},
		{"x86_64", 9, "ipxe-shim.efi", false},
		{"x86_64", 16, "ipxe-shim.efi", true},
		{"aarch64", 11, "ipxe-shim.efi", false},
		{"aarch64", 19, "ipxe-shim.efi", true},
	} {
		n := 0
		for _, f := range Firmwares(c.architecture) {
			if !slices.Contains(f.ClientArch, c.number) {
				continue
			}
			n++
			if f.BootFile != c.file || f.HTTP != c.http {
				t.Errorf("%s, option 93 = %d: %+v", c.architecture, c.number, f)
			}
		}
		if n != 1 {
			t.Errorf("%s, option 93 = %d: %d kinds of firmware", c.architecture, c.number, n)
		}
	}
	// Whatever the table names has to be there, and what the shim starts too.
	for _, architecture := range []string{"x86_64", "aarch64"} {
		for _, f := range Firmwares(architecture) {
			if !Served(architecture, f.BootFile) || !Served(architecture, UEFI) {
				t.Errorf("%s: %s is not served", architecture, f.BootFile)
			}
		}
	}
	if Served("aarch64", BIOS) {
		t.Error("there is no BIOS on aarch64")
	}
}

// The example is the one that was tried on machines with BIOS, UEFI, and UEFI with Secure Boot (gpillon/k4all#558).
func TestExamplesAreThoseThatWereTried(t *testing.T) {
	const tftp = `dhcp-range=192.0.2.50,192.0.2.60,1h
dhcp-option=option:router,192.0.2.1
enable-tftp
tftp-root=/srv/tftp
dhcp-userclass=set:ipxe,iPXE
dhcp-match=set:bios,option:client-arch,0
dhcp-match=set:uefi,option:client-arch,7
dhcp-match=set:uefi,option:client-arch,9
dhcp-boot=tag:bios,tag:!ipxe,undionly.kpxe
dhcp-boot=tag:uefi,tag:!ipxe,ipxe-shim.efi
dhcp-boot=tag:ipxe,cloister.ipxe
`
	const http = `dhcp-range=192.0.2.50,192.0.2.60,1h
dhcp-option=option:router,192.0.2.1
dhcp-match=set:uefihttp,option:client-arch,16
dhcp-option-force=tag:uefihttp,option:vendor-class,HTTPClient
dhcp-boot=tag:uefihttp,` + folder + `ipxe-shim.efi
`
	if got := DnsmasqTFTP("x86_64"); got != tftp {
		t.Errorf("TFTP:\n%s", got)
	}
	if got := DnsmasqHTTP("x86_64", folder); got != http {
		t.Errorf("HTTP:\n%s", got)
	}
}

// docs/bare-metal.md shows the table and the examples from here. CLOISTER_UPDATE_DOCS=1 writes them there.
func TestDocumentationHasTheTable(t *testing.T) {
	const page, place = "../../../../docs/bare-metal.md", "http://<node>:30080/pxe/rack-a/<pass>/"
	b, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	for name, want := range map[string]string{
		"table":        Guide("x86_64", place),
		"table-arm":    Guide("aarch64", place),
		"dnsmasq-tftp": "```\n" + DnsmasqTFTP("x86_64") + "```\n",
		"dnsmasq-http": "```\n" + DnsmasqHTTP("x86_64", place) + "```\n",
	} {
		from, to := "<!-- netboot:"+name+" -->\n", "<!-- /netboot:"+name+" -->"
		before, rest, ok := strings.Cut(doc, from)
		got, after, closed := strings.Cut(rest, to)
		if !ok || !closed {
			t.Errorf("%s has no place for %s", page, name)
			continue
		}
		if got == want {
			continue
		}
		if os.Getenv("CLOISTER_UPDATE_DOCS") == "" {
			t.Errorf("%s: %s is not what the code says; run this test with CLOISTER_UPDATE_DOCS=1. Got:\n%s\nwant:\n%s", page, name, got, want)
			continue
		}
		doc = before + from + want + to + after
	}
	if os.Getenv("CLOISTER_UPDATE_DOCS") != "" {
		if err := os.WriteFile(page, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPins(t *testing.T) {
	sum := regexp.MustCompile(`^[0-9a-f]{64}$`)
	if !sum.MatchString(Pinned.SHA256) || Pinned.Size == 0 ||
		Pinned.URL != "https://github.com/ipxe/ipxe/releases/download/v"+Pinned.Version+"/ipxeboot.tar.gz" {
		t.Errorf("the archive: %+v", Pinned)
	}
	for _, l := range Pinned.Loaders {
		if !sum.MatchString(l.SHA256) || l.Size == 0 {
			t.Errorf("%s is not pinned", l.Place)
		}
		// Only this folder of the release has files with signatures.
		if strings.HasSuffix(l.Name, ".efi") && !strings.Contains(l.Place, "-sb/") {
			t.Errorf("%s has no signature for Secure Boot", l.Place)
		}
	}
}

// archive is a release with the places of the real one, and pins that fit it.
func archive(t *testing.T) ([]byte, Release) {
	t.Helper()
	r := Release{Version: "2.0.0", Loaders: slices.Clone(Pinned.Loaders)}
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for i := range r.Loaders {
		l := &r.Loaders[i]
		data := []byte("program " + l.Place)
		l.Size, l.SHA256 = int64(len(data)), sumOf(data)
		if err := w.WriteHeader(&tar.Header{Name: l.Place, Size: l.Size, Mode: 0o644, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	z.Close()
	r.Size, r.SHA256 = int64(b.Len()), sumOf(b.Bytes())
	return b.Bytes(), r
}

func TestOnlyPinnedFilesAreServed(t *testing.T) {
	good, release := archive(t)
	asked := 0
	body := good
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked++; w.Write(body) }))
	defer srv.Close()
	release.URL = srv.URL
	store := func(dir string, r Release) *Store { return &Store{Dir: dir, Client: srv.Client(), Release: r} }

	t.Run("another archive", func(t *testing.T) {
		body = append(bytes.Clone(good[:len(good)-1]), good[len(good)-1]^1)
		defer func() { body = good }()
		s := store(t.TempDir(), release)
		if err := s.Ensure(context.Background()); err == nil || !strings.Contains(err.Error(), "pinned") {
			t.Errorf("Ensure: %v", err)
		}
		if _, _, err := s.Open("x86_64", Shim); !os.IsNotExist(err) {
			t.Errorf("Open: %v", err)
		}
	})
	t.Run("another file in the archive", func(t *testing.T) {
		r := release
		r.Loaders = slices.Clone(r.Loaders)
		r.Loaders[1].SHA256 = strings.Repeat("0", 64)
		s := store(t.TempDir(), r)
		if err := s.Ensure(context.Background()); err == nil || s.Ready() {
			t.Errorf("Ensure: %v, ready %v", err, s.Ready())
		}
	})
	t.Run("the right one, and after a restart", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "netboot", "1.21.1"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := store(dir, release).Ensure(context.Background()); err != nil {
			t.Fatal(err)
		}
		if left, _ := os.ReadDir(filepath.Join(dir, "netboot")); len(left) != 1 || left[0].Name() != "2.0.0" {
			t.Errorf("left on the volume: %v", left)
		}
		asked = 0
		again := store(dir, release)
		if err := again.Ensure(context.Background()); err != nil || asked != 0 {
			t.Errorf("a restart fetched it again (%d times): %v", asked, err)
		}
		f, l, err := again.Open("aarch64", Shim)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		// A file that changed on the volume is not served: it is fetched again.
		if err := os.WriteFile(f.Name(), []byte("something else"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := store(dir, release).Ensure(context.Background()); err != nil || asked != 1 {
			t.Errorf("after a change on the volume: %d downloads, %v", asked, err)
		}
		if b, _ := os.ReadFile(f.Name()); l.is(b) != nil {
			t.Errorf("the volume has %q", b)
		}
	})
}

// CLOISTER_TEST_IPXE is the pinned archive, downloaded: for whoever changes the pins.
func TestRealArchive(t *testing.T) {
	path := os.Getenv("CLOISTER_TEST_IPXE")
	if path == "" {
		t.Skip("CLOISTER_TEST_IPXE is not set")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, path) }))
	defer srv.Close()
	r := Pinned
	r.URL = srv.URL
	s := &Store{Dir: t.TempDir(), Client: srv.Client(), Release: r}
	if err := s.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, l := range r.Loaders {
		f, _, err := s.Open(l.Architecture, l.Name)
		if err != nil {
			t.Fatal(err)
		}
		st, _ := f.Stat()
		f.Close()
		if st.Size() != l.Size {
			t.Errorf("%s has %d bytes, the pin says %d", l.Place, st.Size(), l.Size)
		}
	}
}
