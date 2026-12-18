package nodeconfig

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/cloudconfig"
	"github.com/kalik1/cloister/operator/internal/metal/ignition"
)

func TestRender(t *testing.T) {
	boot, err := cloudconfig.Parse([]byte("#cloud-config\nruncmd:\n- kubeadm join --config /run/kubeadm/kubeadm-join-config.yaml\n"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Render(boot, Options{
		KubernetesVersion: "v1.36.7", Hostname: "rack-1", SSHAuthorizedKeys: []string{"ssh-ed25519 AAAA me"},
		Network: &v1alpha1.HostNetwork{Address: "192.0.2.10/24"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := ignition.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range c.Storage.Files {
		b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(f.Contents.Source, "data:;base64,"))
		if err != nil {
			t.Fatal(err)
		}
		if _, twice := files[f.Path]; twice {
			t.Errorf("%s is there twice: Ignition refuses that", f.Path)
		}
		files[f.Path] = string(b)
		if f.Path == cloudconfig.ScriptPath && f.Mode != 0o700 {
			t.Errorf("the join token is readable: mode %o", f.Mode)
		}
	}
	for path, want := range map[string]string{
		"/etc/hostname":                  "rack-1\n",
		"/etc/yum.repos.d/cloister.repo": "https://pkgs.k8s.io/core:/stable:/v1.36/rpm/",
		installPath:                      "packages=(kubelet-1.36.7 kubeadm-1.36.7 cri-o)",
		joinPath:                         "/bin/bash " + cloudconfig.ScriptPath,
		cloudconfig.ScriptPath:           "kubeadm join",
		"/etc/NetworkManager/system-connections/cloister.nmconnection": "192.0.2.10/24",
	} {
		if !strings.Contains(files[path], want) {
			t.Errorf("%s: %q is missing", path, want)
		}
	}
	repo, install := files["/etc/yum.repos.d/cloister.repo"], files[installPath]
	for _, r := range repositories {
		key := "gpgkey=file://" + keyDir + "/cloister-" + r.id + ".asc\n"
		fetch := "  fetch_key '" + strings.ReplaceAll(r.keyURL, "%s", "1.36") + "' '" + keyDir + "/cloister-" + r.id + ".asc' " + r.fingerprints[0] + "\n"
		if !strings.Contains(repo, key) || !strings.Contains(install, fetch) {
			t.Errorf("%s: the repository must name the key file that the install script checked:\n%s\n%s", r.id, repo, install)
		}
	}
	if strings.Contains(repo, "gpgkey=http") || strings.Contains(repo, "gpgcheck=0") || strings.Count(repo, "gpgcheck=1") != len(repositories) {
		t.Errorf("a repository takes its key from the server, or checks nothing:\n%s", repo)
	}
	if left := regexp.MustCompile(`@[A-Z_]+@`).FindString(install); left != "" {
		t.Errorf("the install script still has %s", left)
	}
	for path, text := range files {
		if strings.Contains(text, "@") && strings.HasPrefix(path, "/usr/local/bin/") && strings.Contains(text, "@SCRIPT@") {
			t.Errorf("%s has a placeholder left", path)
		}
		if strings.HasPrefix(text, "#!/bin/bash") {
			checkSyntax(t, path, text)
		}
	}
	if len(c.Systemd.Units) != 2 || c.Passwd.Users[0].Name != "core" {
		t.Errorf("units %v, users %v", c.Systemd.Units, c.Passwd.Users)
	}
	if _, err := Render(boot, Options{KubernetesVersion: "v1.36; reboot"}); err == nil {
		t.Error("a version goes into a script: anything else must be refused")
	}
}

func checkSyntax(t *testing.T, name, script string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash here")
	}
	p := filepath.Join(t.TempDir(), "script")
	if err := os.WriteFile(p, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bash, "-n", p).CombinedOutput(); err != nil {
		t.Errorf("%s: %s", name, out)
	}
}
