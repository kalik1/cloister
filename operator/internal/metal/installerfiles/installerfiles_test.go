package installerfiles

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
)

// release is a stand-in for the releases of k4all; files are by address.
type release struct {
	*httptest.Server
	files map[string][]byte
	asked int
}

func newRelease(t *testing.T) *release {
	t.Helper()
	r := &release{files: map[string][]byte{}}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.asked++
		content, ok := r.files[q.URL.Path]
		if !ok {
			http.NotFound(w, q)
			return
		}
		http.ServeContent(w, q, "", time.Time{}, bytes.NewReader(content))
	}))
	t.Cleanup(r.Close)
	return r
}

// publish makes a release; change may spoil the list before its checksum is made.
func (r *release) publish(version, arch string, change func(list map[string]any, files []map[string]any)) k4allv1.InstallerSource {
	var list []map[string]any
	for _, place := range []string{Kernel, Initrd, Stage2, "images/product.img", Updates} {
		content := []byte(version + " " + arch + " " + place)
		name := "k4all-installer-" + version + "-" + arch + "-" + filepath.Base(place)
		r.files["/"+version+"/"+name] = content
		list = append(list, map[string]any{"name": name, "architecture": arch, "path": place, "size": len(content), "sha256": sumOf(content)})
	}
	doc := map[string]any{"schema": 1, "release": version, "files": list}
	if change != nil {
		change(doc, list)
	}
	raw, _ := json.Marshal(doc)
	r.files["/"+version+"/installer-files.json"] = raw
	return k4allv1.InstallerSource{Release: version, ListURL: r.URL + "/" + version + "/installer-files.json", ListSHA256: sumOf(raw)}
}

func quiet(int32) {}

func TestEnsure(t *testing.T) {
	r := newRelease(t)
	source := r.publish("v2.8.6", "x86_64", nil)
	dir := t.TempDir()
	s := &Store{Dir: dir, Client: r.Client()}
	last := int32(0)
	if err := s.Ensure(t.Context(), source, "x86_64", nil, func(p int32) { last = p }); err != nil {
		t.Fatal(err)
	}
	set, ok := s.Ready(KeyOf(source, "x86_64"))
	if !ok || last == 0 {
		t.Fatalf("ready %v, progress %d", ok, last)
	}
	f, err := set.Open(Stage2)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if b, _ := io.ReadAll(f); string(b) != "v2.8.6 x86_64 images/install.img" {
		t.Errorf("%s", b)
	}
	for _, place := range []string{"installer-files.json", "../installer-files.json", ".treeinfo", ""} {
		if _, err := set.Open(place); err == nil {
			t.Errorf("%q can be read", place)
		}
	}

	// The boot server starts again: what is on the volume is checked, and nothing is fetched.
	r.asked = 0
	again := &Store{Dir: dir, Client: r.Client()}
	if err := again.Ensure(t.Context(), source, "x86_64", nil, quiet); err != nil || r.asked != 0 {
		t.Errorf("after a restart: %v, asked %d times", err, r.asked)
	}
	name := filepath.Join(dir, "installer", "x86_64", source.ListSHA256, "k4all-installer-v2.8.6-x86_64-vmlinuz")
	if err := os.WriteFile(name, []byte("something else"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (&Store{Dir: dir, Client: r.Client()}).Ensure(t.Context(), source, "x86_64", nil, quiet); err != nil || r.asked != 1 {
		t.Errorf("a damaged file: %v, asked %d times", err, r.asked)
	}
}

func TestEnsureRefuses(t *testing.T) {
	cases := map[string]struct {
		list  func(doc map[string]any, files []map[string]any)
		after func(*release, *k4allv1.InstallerSource)
		why   string
	}{
		"another list":      {after: func(_ *release, s *k4allv1.InstallerSource) { s.ListSHA256 = strings.Repeat("0", 64) }, why: "is not the approved one"},
		"another release":   {after: func(_ *release, s *k4allv1.InstallerSource) { s.Release = "v2.8.7" }, why: "is of the release v2.8.6"},
		"another format":    {list: func(d map[string]any, _ []map[string]any) { d["schema"] = 2 }, why: "update Cloister"},
		"no kernel":         {list: func(_ map[string]any, f []map[string]any) { f[0]["architecture"] = "aarch64" }, why: "has no images/pxeboot/vmlinuz"},
		"a name with a way": {list: func(_ map[string]any, f []map[string]any) { f[0]["name"] = "../../x" }, why: "not valid"},
		"a place outside":   {list: func(_ map[string]any, f []map[string]any) { f[3]["path"] = "images/../../x" }, why: "not valid"},
		"the list's name":   {list: func(_ map[string]any, f []map[string]any) { f[0]["name"] = "installer-files.json" }, why: "not valid"},
		"twice the same":    {list: func(_ map[string]any, f []map[string]any) { f[1]["path"] = f[0]["path"] }, why: "not valid"},
		"other bytes": {after: func(r *release, _ *k4allv1.InstallerSource) {
			r.files["/v2.8.6/k4all-installer-v2.8.6-x86_64-install.img"] = []byte("v2.8.6 x86_64 images/INSTALL.img")
		}, why: "is not the one of the release"},
		"more bytes": {after: func(r *release, _ *k4allv1.InstallerSource) {
			r.files["/v2.8.6/k4all-installer-v2.8.6-x86_64-install.img"] = bytes.Repeat([]byte("x"), 5000)
		}, why: "larger than it should be"},
		"a file that is not there": {after: func(r *release, _ *k4allv1.InstallerSource) {
			delete(r.files, "/v2.8.6/k4all-installer-v2.8.6-x86_64-install.img")
		}, why: "404"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRelease(t)
			source := r.publish("v2.8.6", "x86_64", c.list)
			if c.after != nil {
				c.after(r, &source)
			}
			s := &Store{Dir: t.TempDir(), Client: r.Client()}
			err := s.Ensure(t.Context(), source, "x86_64", nil, quiet)
			if err == nil || !strings.Contains(err.Error(), c.why) {
				t.Errorf("got %v", err)
			}
			if _, ok := s.Ready(KeyOf(source, "x86_64")); ok {
				t.Error("the files are served")
			}
		})
	}
}

// A release goes when another one is asked for and no machine needs it, and at once when the room is short.
func TestOldReleasesGo(t *testing.T) {
	r := newRelease(t)
	free := int64(1 << 40)
	s := &Store{Dir: t.TempDir(), Client: r.Client(), Free: func(string) (int64, error) { return free, nil }}
	old, arm, next := r.publish("v2.8.6", "x86_64", nil), r.publish("v2.8.7", "aarch64", nil), r.publish("v2.8.8", "x86_64", nil)
	here := func(source k4allv1.InstallerSource, arch string) bool {
		_, ready := s.Ready(KeyOf(source, arch))
		_, err := os.Stat(s.dir(KeyOf(source, arch)))
		if ready != (err == nil) {
			t.Errorf("%s: ready %v, on the volume %v", source.Release, ready, err == nil)
		}
		return ready
	}
	ensure := func(source k4allv1.InstallerSource, arch string, used map[Key]bool) error {
		return s.Ensure(t.Context(), source, arch, used, quiet)
	}
	if err := ensure(old, "x86_64", nil); err != nil {
		t.Fatal(err)
	}
	if err := ensure(arm, "aarch64", nil); err != nil || !here(old, "x86_64") {
		t.Fatalf("%v; the other architecture must stay", err)
	}
	if err := ensure(next, "x86_64", map[Key]bool{KeyOf(old, "x86_64"): true}); err != nil || !here(old, "x86_64") || !here(next, "x86_64") {
		t.Fatalf("%v; a machine is being installed with the old one", err)
	}
	last := r.publish("v2.8.9", "x86_64", nil)
	if err := ensure(last, "x86_64", nil); err != nil || here(old, "x86_64") || here(next, "x86_64") || !here(arm, "aarch64") {
		t.Fatalf("%v; the old ones must go", err)
	}

	free = 1 << 20
	more := r.publish("v2.9.0", "x86_64", nil)
	if err := ensure(more, "x86_64", nil); err == nil || !strings.Contains(err.Error(), "make the volume bigger") {
		t.Errorf("no room: %v", err)
	}
	if here(arm, "aarch64") || here(last, "x86_64") {
		t.Error("the room is short, and unused files stay")
	}
}
