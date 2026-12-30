package bootserver

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/enrol"
	"github.com/kalik1/cloister/operator/internal/metal/isoeditor/isotest"
	"github.com/kalik1/cloister/operator/internal/metal/netboot"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

const (
	fedoraShim = "the shim that Fedora CoreOS brings"
	firmwareUA = "UefiHttpBoot/1.0"
	ipxeUA     = "iPXE/2.0.0"
)

// network gives the boot server what it downloads: Fedora CoreOS with a shim in it, and iPXE.
func (l *lab) network() {
	l.t.Helper()
	dir := filepath.Join(l.s.DataDir, "x86_64")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		l.t.Fatal(err)
	}
	iso := isotest.ISO(map[string]string{"images/efiboot.img": string(isotest.FAT("BOOTX64.EFI", []byte(fedoraShim), false))})
	if err := os.WriteFile(filepath.Join(dir, "45.0.0.iso"), iso, 0o644); err != nil {
		l.t.Fatal(err)
	}
	l.s.cache.StreamsURL = l.http.URL + "/none/" // Fedora does not answer: the file that is there is taken
	if err := l.s.syncImages(context.Background(), l.s.live.Load()); err != nil {
		l.t.Fatal(err)
	}

	release := netboot.Release{Version: "test"}
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, name := range []string{netboot.Shim, netboot.UEFI, netboot.BIOS} {
		data := []byte("iPXE's " + name)
		release.Loaders = append(release.Loaders, netboot.Loader{Architecture: "x86_64", Name: name, Place: "x/" + name, Size: int64(len(data)), SHA256: sum(data)})
		if err := w.WriteHeader(&tar.Header{Name: "x/" + name, Size: int64(len(data)), Mode: 0o644, Typeflag: tar.TypeReg}); err != nil {
			l.t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			l.t.Fatal(err)
		}
	}
	w.Close()
	z.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(b.Bytes()) }))
	l.t.Cleanup(srv.Close)
	release.URL, release.Size, release.SHA256 = srv.URL, int64(b.Len()), sum(b.Bytes())
	l.s.loaders.Release = release
	if err := l.s.loaders.Ensure(context.Background()); err != nil {
		l.t.Fatal(err)
	}
}

// folder is the path that the DHCP server names for a media.
func (l *lab) folder(m string) string {
	l.t.Helper()
	u, err := signedurl.FolderURL(l.s.live.Load().signingKey, "http://x", m, l.clock.Add(24*time.Hour))
	if err != nil {
		l.t.Fatal(err)
	}
	return strings.TrimPrefix(u, "http://x")
}

var addresses = regexp.MustCompile(`http://192\.0\.2\.1:30080\S+`)

// walk goes the way of a machine, from the address of the DHCP server to the live system's settings, and returns the
// answers by their file.
func (l *lab) walk(m string) map[string]string {
	l.t.Helper()
	got := map[string]string{}
	fetch := func(path, by string) string {
		resp, body := l.get(l.http, path, map[string]string{"User-Agent": by})
		at, _, _ := strings.Cut(path, "?")
		if resp.StatusCode != http.StatusOK {
			l.t.Fatalf("%s: %d %s", at, resp.StatusCode, body)
		}
		got[at[strings.LastIndex(at, "/")+1:]] = body
		return body
	}
	folder := l.folder(m)
	fetch(folder+netboot.Shim, firmwareUA)
	fetch(folder+netboot.UEFI, firmwareUA)
	script := fetch(folder+netboot.AutoScript, ipxeUA)
	fetch(folder+netboot.Script, ipxeUA)
	next := addresses.FindAllString(script, -1)
	if len(next) != 1 {
		l.t.Fatalf("the first script leads to %q:\n%s", next, script)
	}
	script = fetch(strings.TrimPrefix(next[0], "http://192.0.2.1:30080"), ipxeUA)
	for _, u := range addresses.FindAllString(script, -1) {
		if p, err := url.Parse(u); err == nil && (strings.HasSuffix(p.Path, "/config.ign") || strings.HasSuffix(p.Path, "/shim.efi")) {
			fetch(p.RequestURI(), ipxeUA)
		}
	}
	return got
}

// agentToken is the token in a live system's settings.
func agentToken(t *testing.T, config string) string {
	t.Helper()
	var c struct {
		Storage struct {
			Files []struct {
				Path     string
				Contents struct{ Source string }
			}
		}
	}
	if err := json.Unmarshal([]byte(config), &c); err != nil {
		t.Fatal(err)
	}
	for _, f := range c.Storage.Files {
		if f.Path != protocol.AgentConfigPath {
			continue
		}
		var a protocol.AgentConfig
		if err := json.Unmarshal(decode(t, f.Contents.Source), &a); err != nil {
			t.Fatal(err)
		}
		return a.Token
	}
	t.Fatal("the config has no settings for the agent")
	return ""
}

func TestStartFromTheNetwork(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	l.network()
	got := l.walk("rack")
	for file, want := range map[string]string{netboot.Shim: "iPXE's ipxe-shim.efi", netboot.UEFI: "iPXE's ipxe.efi", shimFile: fedoraShim} {
		if got[file] != want {
			t.Errorf("%s: got %.60q, want %q", file, got[file], want)
		}
	}
	if got[netboot.Script] != got[netboot.AutoScript] {
		t.Error("the two names of the first script have different scripts")
	}
	// Under Secure Boot the kernel starts through the shim; an iPXE that has no such command goes on.
	if !regexp.MustCompile(`(?m)^iseq \$\{platform\} efi && shim http://\S+/pxe/rack/shim\.efi\?\S+ \|\|\nboot\n$`).MatchString(got["boot.ipxe"]) {
		t.Errorf("the script does not use the shim before it starts the kernel:\n%s", got["boot.ipxe"])
	}
	if resp, body := l.get(l.http, l.folder("rack")+netboot.BIOS, nil); resp.StatusCode != http.StatusOK || body != "iPXE's undionly.kpxe" {
		t.Errorf("BIOS: %d %.60q", resp.StatusCode, body)
	}
	// UEFI HTTP Boot asks for the size first.
	resp, err := http.Head(l.http.URL + l.folder("rack") + netboot.Shim)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength != int64(len(got[netboot.Shim])) || resp.Header.Get("Content-Type") != "application/efi" {
		t.Errorf("HEAD: %d, %d bytes, %s", resp.StatusCode, resp.ContentLength, resp.Header.Get("Content-Type"))
	}
}

// Everything up to the live system goes over plain HTTP: whoever listens must find nothing to use.
func TestFirstStepHoldsNoSecret(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	l.network()
	got := l.walk("rack")
	for _, file := range []string{netboot.Script, "boot.ipxe", "config.ign"} {
		if got[file] == "" {
			t.Fatalf("%s was not looked at", file)
		}
	}
	live := l.s.live.Load()
	secrets := map[string]string{"the media's token": l.token("rack")}
	for name, key := range map[string][]byte{"the signing key": live.signingKey, "the enrolment key": live.enrolmentKey} {
		secrets[name] = string(key)
		secrets[name+" in base64"] = base64.StdEncoding.EncodeToString(key)
		secrets[name+" in hex"] = hex.EncodeToString(key)
	}
	for file, body := range got {
		all := body
		for _, m := range regexp.MustCompile(`data:;base64,[A-Za-z0-9+/=]+`).FindAllString(body, -1) {
			all += string(decode(t, m))
		}
		for name, secret := range secrets {
			if strings.Contains(all, secret) {
				t.Errorf("%s holds %s", file, name)
			}
		}
		if strings.Contains(all, "PRIVATE KEY") {
			t.Errorf("%s holds a private key", file)
		}
	}
	// What it does hold lets one machine ask, for a while. It counts as a start from the network.
	if token, err := enrol.Parse(agentToken(t, got["config.ign"])); err != nil || token.Kind != enrol.KindTicket {
		t.Errorf("the token is a %q: %v", token.Kind, err)
	}
}

// Firmware waits a minute for the text of an answer that has none, and a shim asks for three files that are not there.
func TestMissingFileIsAnsweredWithAText(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil), bootMedia("gone", func(m *v1alpha1.BootMedia) { m.Spec.Revoked = true }),
		bootMedia("arm", func(m *v1alpha1.BootMedia) { m.Spec.Architecture = "aarch64" }))
	before, _ := l.get(l.http, l.folder("rack")+netboot.Shim, nil)
	if before.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("before iPXE is there: %d", before.StatusCode)
	}
	l.network()
	folder := l.folder("rack")
	for path, want := range map[string]int{
		folder + "revocations_sku.efi":                   http.StatusNotFound,
		folder + "revocations_sbat.efi":                  http.StatusNotFound,
		folder + "shim_certificate_0.efi":                http.StatusNotFound,
		folder + "config.ign":                            http.StatusNotFound,
		l.folder("arm") + netboot.BIOS:                   http.StatusNotFound,
		l.link("/pxe/rack/grubx64.efi"):                  http.StatusNotFound,
		"/EFI/fedora/grubx64.efi":                        http.StatusNotFound,
		l.folder("gone") + netboot.Shim:                  http.StatusGone,
		l.folder("nobody") + netboot.Shim:                http.StatusNotFound,
		strings.Replace(folder, "rack", "gone", 1) + "x": http.StatusForbidden,
		"/pxe/rack/x/" + netboot.Shim:                    http.StatusForbidden,
	} {
		resp, body := l.get(l.http, path, nil)
		if resp.StatusCode != want || len(strings.TrimSpace(body)) < 10 || resp.ContentLength != int64(len(body)) {
			t.Errorf("%s: %d with %d bytes (%q), want %d and a text", path, resp.StatusCode, resp.ContentLength, body, want)
		}
	}
	// A person who looks there reads which files exist.
	if _, body := l.get(l.http, folder+"grubx64.efi", nil); !strings.Contains(body, netboot.Shim) || !strings.Contains(body, netboot.Script) {
		t.Errorf("the text does not help: %q", body)
	}
}

// The folder of a network start has its signature in the path. Who may read the boot server's log may not start machines.
func TestLogHoldsNoSignature(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	l.network()
	var log bytes.Buffer
	l.s.Log = slog.New(slog.NewTextHandler(&log, nil))
	// A volume with a fault: a file is where the folder should be.
	files := filepath.Join(l.s.DataDir, "netboot", "test", "x86_64")
	if err := os.RemoveAll(files); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	folder := l.folder("rack")
	if resp, _ := l.get(l.http, folder+netboot.Shim, nil); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("got %d, want an error of the server", resp.StatusCode)
	}
	if pass := strings.Split(folder, "/")[3]; strings.Contains(log.String(), pass) {
		t.Errorf("the log has the signature of the folder: %s", log.String())
	}
	if !strings.Contains(log.String(), "/pxe/rack/<pass>/"+netboot.Shim) {
		t.Errorf("the log does not say which file: %s", log.String())
	}
}

func TestStatusShowsHowFarANetworkStartCame(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	l.network()
	status := func() *v1alpha1.NetworkStartStatus {
		t.Helper()
		if err := l.s.syncImages(context.Background(), l.s.live.Load()); err != nil {
			t.Fatal(err)
		}
		m := &v1alpha1.BootMedia{}
		if err := l.client.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: "rack"}, m); err != nil {
			t.Fatal(err)
		}
		return m.Status.NetworkStart
	}
	// Somebody who fills the TFTP server is no machine.
	l.get(l.http, l.folder("rack")+netboot.Shim, map[string]string{"User-Agent": "curl/8.21.0"})
	l.get(l.http, l.folder("rack")+"no-such-file", map[string]string{"User-Agent": firmwareUA})
	if s := status(); s != nil {
		t.Errorf("before any machine: %+v", s)
	}
	l.get(l.http, l.folder("rack")+netboot.Shim, map[string]string{"User-Agent": firmwareUA})
	if s := status(); s == nil || s.File != netboot.Shim || !s.At.Time.Equal(l.clock) {
		t.Errorf("after the firmware: %+v", s)
	}
	l.clock = l.clock.Add(time.Minute)
	l.get(l.http, l.link("/pxe/rack/config.ign"), map[string]string{"User-Agent": "Ignition/2.26.0"})
	want := v1alpha1.NetworkStartStatus{File: "config.ign", At: metav1.NewTime(l.clock)}
	if s := status(); s == nil || s.File != want.File || !s.At.Equal(&want.At) {
		t.Errorf("after the live system: %+v", s)
	}
	// The boot server forgets when it restarts, and the status stays.
	l.s.asked = networkStarts{}
	if s := status(); s == nil || s.File != want.File {
		t.Errorf("after a restart: %+v", s)
	}
}

func TestLoadersWaitForAMedia(t *testing.T) {
	l := newLab(t)
	all := []v1alpha1.BootMedia{*bootMedia("gone", func(m *v1alpha1.BootMedia) { m.Spec.Revoked = true })}
	if l.s.anyUsable(l.s.live.Load(), all) {
		t.Error("a revoked media needs no loaders")
	}
	if all = append(all, *bootMedia("rack", nil)); !l.s.anyUsable(l.s.live.Load(), all) {
		t.Error("a media that is valid needs them")
	}
}

// fromTheNetwork is the token that a machine gets which goes the whole way from the DHCP server's address.
func (l *lab) fromTheNetwork(m string) string {
	l.t.Helper()
	l.network()
	return agentToken(l.t, l.walk(m)["config.ign"])
}
