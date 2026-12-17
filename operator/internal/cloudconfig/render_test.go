package cloudconfig

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// runScript runs a rendered script for real. The files it writes belong to whoever runs the test.
func runScript(t *testing.T, c *Config) (string, error) {
	t.Helper()
	owner := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	for i := range c.Files {
		if c.Files[i].Owner == "" {
			c.Files[i].Owner = owner
		}
	}
	script, err := c.Script()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bash", "-n", "-c", string(script)).CombinedOutput(); err != nil {
		t.Fatalf("the script has a syntax error: %v\n%s", err, out)
	}
	path := filepath.Join(t.TempDir(), "script")
	if err := os.WriteFile(path, script, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", path).CombinedOutput()
	return string(out), err
}

func TestScriptWritesFiles(t *testing.T) {
	all := make([]byte, 256*9)
	for i := range all {
		all[i] = byte(i)
	}
	nasty := "it's $(reboot) `id` \"q\" \\ \nCLOISTER_EOF\n{{ x }}"
	for name, f := range map[string]File{
		"text":          {Path: "a/b/text", Content: []byte("hello\n"), Mode: 0o644},
		"no newline":    {Path: "nonl", Content: []byte("hello"), Mode: 0o600},
		"empty":         {Path: "empty", Content: nil, Mode: 0o640},
		"binary":        {Path: "bin", Content: all, Mode: 0o755},
		"shell in text": {Path: "nasty", Content: []byte(nasty), Mode: 0o400},
		"odd path":      {Path: "it's a $(dir)/fi le;x", Content: []byte("y"), Mode: 0o644},
		"setuid":        {Path: "suid", Content: []byte("y"), Mode: 0o4755},
		"57 bytes":      {Path: "line", Content: all[:57], Mode: 0o644}, // exactly one line of base64
	} {
		t.Run(name, func(t *testing.T) {
			f.Path = filepath.Join(t.TempDir(), f.Path)
			if out, err := runScript(t, &Config{Files: []File{f}}); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			got, err := os.ReadFile(f.Path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(f.Content) {
				t.Errorf("content: got %q", got)
			}
			mode, err := exec.Command("stat", "-c", "%04a", f.Path).Output()
			if err != nil {
				t.Fatal(err)
			}
			if want := fmt.Sprintf("%04o", uint32(f.Mode)); strings.TrimSpace(string(mode)) != want {
				t.Errorf("mode %s, want %s", mode, want)
			}
		})
	}
}

func TestScriptReplacesAndAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("old old old\n"), 0o777); err != nil {
		t.Fatal(err)
	}
	c := &Config{Files: []File{{Path: path, Content: []byte("new\n"), Mode: 0o600}, {Path: path, Content: []byte("more\n"), Mode: 0o600, Append: true}}}
	if out, err := runScript(t, c); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, _ := os.ReadFile(path); string(got) != "new\nmore\n" {
		t.Errorf("got %q", got)
	}
}

func TestScriptCommands(t *testing.T) {
	out, err := runScript(t, &Config{
		BootCommands: []Command{{Shell: "X='a b'"}},
		RunCommands: []Command{
			{Shell: `echo "shared: $X" 'single '\''quote'\'''`},
			{Args: []string{"printf", "<%s>", "a b", "it's", "$HOME", ""}},
			{Shell: "if true; then\n  echo multi\nfi"},
			{Shell: "false || true"},
		},
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"shared: a b single 'quote'", "<a b><it's><$HOME><>", "multi", "cloister: done"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
}

// "kubeadm join && echo success" is a list: bash's errexit would not stop at its failure.
func TestScriptStopsAtAFailure(t *testing.T) {
	out, err := runScript(t, &Config{RunCommands: []Command{{Shell: "false && echo success"}, {Shell: "echo too-far"}}})
	if err == nil {
		t.Error("the script succeeded")
	}
	if strings.Contains(out, "too-far") || !strings.Contains(out, "command 1 failed with status 1") {
		t.Errorf("got\n%s", out)
	}
}

func TestScriptUsers(t *testing.T) {
	c := &Config{Users: []User{{Name: "ops", Groups: []string{"wheel"}, Sudo: []string{"ALL=(ALL) NOPASSWD:ALL"}, Gecos: "it's ops", SSHAuthorizedKeys: []string{"ssh-ed25519 AAAA it's me"}}}}
	s, err := c.Script()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"useradd --create-home --comment 'it'\\''s ops' --groups 'wheel' 'ops'",
		"groupadd 'wheel'",
		`'ssh-ed25519 AAAA it'\''s me'`,
		"cloister_file '/etc/sudoers.d/90-cloister-ops' 0440 'root:root' replace",
		base64.StdEncoding.EncodeToString([]byte("ops ALL=(ALL) NOPASSWD:ALL\n")),
	} {
		if !strings.Contains(string(s), want) {
			t.Errorf("no %q", want)
		}
	}
	if out, err := exec.Command("bash", "-n", "-c", string(s)).CombinedOutput(); err != nil {
		t.Errorf("syntax: %v %s", err, out)
	}
}

func TestCloudInitOnlyKeysAreRefused(t *testing.T) {
	c, err := Parse([]byte("#cloud-config\nntp: {enabled: true}\nmounts: [[a, b]]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Script(); err == nil || !strings.Contains(err.Error(), "mounts, ntp") {
		t.Errorf("Script: %v", err)
	}
	if _, err := c.Ignition(IgnitionOptions{}); err == nil {
		t.Error("Ignition dropped them in silence")
	}
	if out, err := c.UserData(); err != nil || !strings.Contains(string(out), "ntp:") {
		t.Errorf("UserData lost them: %v %s", err, out)
	}
}

func TestIgnition(t *testing.T) {
	c, err := Parse([]byte(cabpk))
	if err != nil {
		t.Fatal(err)
	}
	for _, without := range []bool{false, true} {
		raw, err := c.Ignition(IgnitionOptions{Hostname: "m1", SSHAuthorizedKeys: []string{"k"}, WithoutUnit: without})
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Ignition struct{ Version string }
			Passwd   struct {
				Users []struct {
					Name              string
					SSHAuthorizedKeys []string
				}
			}
			Storage struct {
				Files []struct {
					Path     string
					Mode     int
					Contents struct{ Source string }
				}
			}
			Systemd struct {
				Units []struct {
					Name, Contents string
					Enabled        bool
				}
			}
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.Ignition.Version != "3.4.0" || got.Passwd.Users[0].Name != "core" {
			t.Errorf("got %s", raw)
		}
		f := got.Storage.Files[0]
		script, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(f.Contents.Source, "data:;base64,"))
		if want, _ := c.Script(); err != nil || f.Path != ScriptPath || f.Mode != 0o700 || string(script) != string(want) {
			t.Errorf("the script file is wrong: %s %o %v", f.Path, f.Mode, err)
		}
		if without {
			if len(got.Systemd.Units) != 0 {
				t.Error("a unit although none was wanted")
			}
			continue
		}
		u := got.Systemd.Units[0]
		for _, want := range []string{"After=network-online.target", "ConditionPathExists=!" + DonePath, "ExecStart=/bin/bash " + ScriptPath} {
			if !u.Enabled || !strings.Contains(u.Contents, want) {
				t.Errorf("unit without %q", want)
			}
		}
	}
}

// What cloud-init gets back must mean the same as what came in.
func TestUserDataRoundTrip(t *testing.T) {
	c, err := Parse([]byte(cabpk))
	if err != nil {
		t.Fatal(err)
	}
	c = c.Replace("cloister://vm/demo/n1", "n1")
	out, err := c.UserData()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), "#cloud-config\n") {
		t.Errorf("header: %.40s", out)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, c) {
		t.Errorf("got  %+v\nwant %+v", back, c)
	}
}
