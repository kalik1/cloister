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

	"go.yaml.in/yaml/v3"
)

// runScript runs a rendered script for real. The files it writes belong to whoever runs the test.
func runScript(t *testing.T, c *Config) (string, error) {
	t.Helper()
	return runStubbed(t, c, "")
}

// runStubbed is runScript with shell functions defined first, which stand in for programs: a test must not make
// users on the machine it runs on.
func runStubbed(t *testing.T, c *Config, stubs string) (string, error) {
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
	if err := os.WriteFile(path, append([]byte(stubs+"\n"), script...), 0o600); err != nil {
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

// A key must not be readable by others for a moment, also in a file that an append makes. chown runs between the
// write and the chmod, so it sees the mode the file was born with.
func TestFilesAreBornPrivate(t *testing.T) {
	for name, appends := range map[string]bool{"replace": false, "append": true} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			seen := filepath.Join(dir, "seen")
			stub := `chown() { stat -c %a -- "${@: -1}" >> ` + quote(seen) + `; }`
			f := File{Path: filepath.Join(dir, "sub", "key"), Content: []byte("secret\n"), Mode: 0o600, Append: appends}
			if out, err := runStubbed(t, &Config{Files: []File{f}}, stub); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if got, _ := os.ReadFile(seen); string(got) != "600\n" {
				t.Errorf("before its mode was set the file had the mode %q", got)
			}
			if got, err := os.ReadFile(f.Path); err != nil || string(got) != "secret\n" {
				t.Errorf("content %q %v", got, err)
			}
		})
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

// userStubs record what the script does to accounts, in the order it does it. No account exists before.
func userStubs(log string, usermodStatus int) string {
	return fmt.Sprintf(`id() { return 1; }
useradd() { echo "useradd $*" >> %[1]s; }
usermod() { echo "usermod $*" >> %[1]s; return %[2]d; }`, quote(log), usermodStatus)
}

// A password hash alone must not open an account that the bootstrap data keeps locked or calls inactive.
func TestScriptClosesAccounts(t *testing.T) {
	for name, tc := range map[string]struct {
		user User
		want string
	}{
		"a hash, locked":   {User{Name: "u", PasswordHash: "$6$h", LockPassword: true}, "useradd --create-home --password $6$h u\nusermod --lock u\n"},
		"a hash, open":     {User{Name: "u", PasswordHash: "$6$h"}, "useradd --create-home --password $6$h u\n"},
		"no hash, locked":  {User{Name: "u", LockPassword: true}, "useradd --create-home u\nusermod --lock u\n"},
		"inactive":         {User{Name: "u", PasswordHash: "$6$h", LockPassword: true, ExpireDate: AlreadyExpired}, "useradd --create-home --password $6$h u\nusermod --lock --expiredate 1970-01-02 u\n"},
		"open until a day": {User{Name: "u", PasswordHash: "$6$h", ExpireDate: "2030-12-31"}, "useradd --create-home --password $6$h u\nusermod --expiredate 2030-12-31 u\n"},
	} {
		t.Run(name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "log")
			if out, err := runStubbed(t, &Config{Users: []User{tc.user}}, userStubs(log, 0)); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if got, _ := os.ReadFile(log); string(got) != tc.want {
				t.Errorf("got\n%s", got)
			}
		})
	}
	t.Run("a lock that fails stops the node", func(t *testing.T) {
		log := filepath.Join(t.TempDir(), "log")
		c := &Config{Users: []User{{Name: "u", PasswordHash: "$6$h", LockPassword: true}}, RunCommands: []Command{{Shell: "echo too-far"}}}
		out, err := runStubbed(t, c, userStubs(log, 1))
		if err == nil || strings.Contains(out, "too-far") || !strings.Contains(out, "cannot close the account u") {
			t.Errorf("%v\n%s", err, out)
		}
	})
}

// cloud-init gets every user with the lock said in words, and an inactive one as an account that has ended.
func TestUserDataClosesAccounts(t *testing.T) {
	c, err := Parse([]byte(`#cloud-config
users:
  - {name: locked, passwd: $6$a}
  - {name: locked-too, passwd: $6$b, lock_passwd: true}
  - {name: open, passwd: $6$c, lock_passwd: false}
  - {name: off, passwd: $6$d, lock_passwd: false, inactive: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.UserData()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Users []map[string]any `yaml:"users"`
	}
	// The first entry is "default", a text: only the maps are of interest.
	var all struct {
		Users []yaml.Node `yaml:"users"`
	}
	if err := yaml.Unmarshal(out, &all); err != nil {
		t.Fatal(err)
	}
	for _, n := range all.Users[1:] {
		m := map[string]any{}
		if err := n.Decode(&m); err != nil {
			t.Fatal(err)
		}
		doc.Users = append(doc.Users, m)
	}
	want := []map[string]any{
		{"name": "locked", "passwd": "$6$a", "lock_passwd": true},
		{"name": "locked-too", "passwd": "$6$b", "lock_passwd": true},
		{"name": "open", "passwd": "$6$c", "lock_passwd": false},
		{"name": "off", "passwd": "$6$d", "lock_passwd": false, "expiredate": AlreadyExpired},
	}
	if !reflect.DeepEqual(doc.Users, want) {
		t.Errorf("got %v\n%s", doc.Users, out)
	}
	if back, err := Parse(out); err != nil || !reflect.DeepEqual(back, c) {
		t.Errorf("read again: %v\ngot  %+v\nwant %+v", err, back, c)
	}
}

// Parse writes the node name's placeholder wherever the Jinja expression was, also in what it does not interpret.
func TestReplaceReachesEveryText(t *testing.T) {
	c, err := Parse([]byte(`## template: jinja
#cloud-config
hostname: '{{ ds.meta_data.local_hostname }}'
fqdn: "{{ v1.local_hostname }}.example.org"
mounts:
  - [/dev/vdb, '/data/{{ ds.meta_data.local_hostname }}', ext4]
ntp: {enabled: true, servers: [10.0.0.1]}
labels: {'{{ ds.meta_data.local_hostname }}': 3}
users:
  - name: ops
    gecos: 'Operator of {{ ds.meta_data.local_hostname }}'
    homedir: '/home/{{ ds.meta_data.local_hostname }}'
    sudo: ['ALL=(ALL) NOPASSWD: /usr/bin/journalctl -M {{ ds.meta_data.local_hostname }}']
    ssh_authorized_keys: ['ssh-ed25519 AAAA ops@{{ ds.meta_data.local_hostname }}']
runcmd:
  - [echo, CLOISTER_PROVIDER_ID]
`))
	if err != nil {
		t.Fatal(err)
	}
	before, err := c.UserData()
	if err != nil {
		t.Fatal(err)
	}
	n := c.Replace("cloister://vm/demo/n1", "n1")
	out, err := n.UserData()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "CLOISTER_") {
		t.Errorf("a placeholder reaches the node:\n%s", out)
	}
	for _, want := range []string{"hostname: n1\n", "fqdn: n1.example.org", "/data/n1", "Operator of n1", "homedir: /home/n1", "journalctl -M n1", "ops@n1", "n1: 3", "cloister://vm/demo/n1", "enabled: true", "10.0.0.1"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	// A template is the same for every machine: the first node must not leave its name in it.
	if again, _ := c.UserData(); string(again) != string(before) {
		t.Errorf("Replace changed the config it was called on:\n%s", again)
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
		// The unit tries again after a failure, and kubeadm refuses to join over what a failed join left.
		reset, start := strings.Index(u.Contents, "\n"+ResetBeforeJoin+"\n"), strings.Index(u.Contents, "\nExecStart=")
		if reset < 0 || reset > start || !strings.Contains(u.Contents, "Restart=on-failure") {
			t.Errorf("the next try would fail on the files of the last one:\n%s", u.Contents)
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
