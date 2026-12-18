package nodeconfig

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The scripts of the three kinds of node, each with its own copy of the check.
var scripts = map[string]string{
	"Fedora CoreOS on a physical machine": "install.sh",
	"a virtual machine":                   "../../core/node/install.sh",
	"a machine somebody joins by hand":    "../../gateway/issue/join.sh",
}

var (
	pinnedKey = regexp.MustCompile(`(?ms)^# pinned_key FILE.*?^pinned_key\(\) \{.*?^\}\n`)
	pins      = regexp.MustCompile(`(?m)^(\w+_(?i:keys))=\(([0-9A-F ]+)\)$`)
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// pinned runs a script's pinned_key on a key file.
func pinned(t *testing.T, function, file string, fingerprints ...string) bool {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash here")
	}
	if _, err := exec.LookPath("gpg"); err != nil {
		t.Skip("no gpg here")
	}
	script := filepath.Join(t.TempDir(), "check.sh")
	if err := os.WriteFile(script, []byte("set -euo pipefail\n"+function+"pinned_key \"$@\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, append([]string{script, file}, fingerprints...)...)
	cmd.Env = append(os.Environ(), "TMPDIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if _, refused := err.(*exec.ExitError); err != nil && !refused {
		t.Fatalf("%v: %s", err, out)
	}
	return err == nil
}

// The keys in testdata are the projects' real ones, as their servers had them in 2026-12.
func TestPinnedKey(t *testing.T) {
	function := pinnedKey.FindString(installScript)
	if function == "" {
		t.Fatal("the install script has no pinned_key")
	}
	kubernetes, crio := repositories[0].fingerprints[0], repositories[1].fingerprints[0]
	dir := t.TempDir()
	write := func(name string, parts ...string) string {
		t.Helper()
		var all []byte
		for _, p := range parts {
			all = append(all, []byte(read(t, p))...)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, all, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	both := write("both", "testdata/kubernetes.asc", "testdata/cri-o.asc")
	for name, c := range map[string]struct {
		file    string
		allowed []string
		want    bool
	}{
		"the project's key":                {"testdata/kubernetes.asc", []string{kubernetes}, true},
		"while a new key is announced":     {"testdata/kubernetes.asc", []string{"0000000000000000000000000000000000000000", kubernetes}, true},
		"another project's key":            {"testdata/cri-o.asc", []string{kubernetes}, false},
		"the key and a stranger's with it": {both, []string{kubernetes}, false},
		"two keys, both pinned":            {both, []string{kubernetes, crio}, true},
		"nothing pinned":                   {"testdata/kubernetes.asc", nil, false},
		"only the end of the fingerprint":  {"testdata/kubernetes.asc", []string{kubernetes[24:]}, false},
		"an empty answer":                  {write("empty"), []string{kubernetes}, false},
		"a page instead of a key":          {write("page", "keys_test.go"), []string{kubernetes}, false},
		"no file":                          {filepath.Join(dir, "none"), []string{kubernetes}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := pinned(t, function, c.file, c.allowed...); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// Every script checks in the same way, and against the same fingerprints.
func TestScriptsPinTheSameKeys(t *testing.T) {
	want := pinnedKey.FindString(installScript)
	keys := map[string]string{"kubernetes": "testdata/kubernetes.asc", "docker_deb": "testdata/docker-deb.asc", "docker_rpm": "testdata/docker-rpm.asc"}
	for name, path := range scripts {
		t.Run(name, func(t *testing.T) {
			text := read(t, path)
			if got := pinnedKey.FindString(text); got != want {
				t.Errorf("%s has another pinned_key than the others:\n%s", path, got)
			}
			if strings.Contains(text, "gpgkey=http") {
				t.Errorf("%s lets the package manager fetch a key by itself", path)
			}
			for _, m := range pins.FindAllStringSubmatch(text, -1) {
				file, known := keys[strings.TrimSuffix(strings.ToLower(m[1]), "_keys")]
				if !known {
					t.Errorf("%s pins %s, and no key in testdata says what that is", path, m[1])
					continue
				}
				fingerprints := strings.Fields(m[2])
				if !pinned(t, want, file, fingerprints...) {
					t.Errorf("%s: %s does not fit the project's key %s", path, m[1], file)
				}
				if strings.HasPrefix(strings.ToLower(m[1]), "kubernetes") && !slices.Equal(fingerprints, repositories[0].fingerprints) {
					t.Errorf("%s pins %v for Kubernetes, the physical machines %v", path, fingerprints, repositories[0].fingerprints)
				}
			}
			// Every download of a key is followed by the check, before the key is used.
			if n := strings.Count(text, "pinned_key "); n < 2 {
				t.Errorf("%s never calls pinned_key", path)
			}
		})
	}
	if !pinned(t, want, "testdata/cri-o.asc", repositories[1].fingerprints...) {
		t.Error("the pinned fingerprint of CRI-O does not fit its key")
	}
}
