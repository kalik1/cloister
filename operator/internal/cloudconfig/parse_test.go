package cloudconfig

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

// cabpk is what Cluster API v1.14's kubeadm bootstrap provider writes for a worker, spacing included.
const cabpk = `## template: jinja
#cloud-config

write_files:
-   path: /etc/cloister/template
    encoding: "base64"
    owner: root:root
    permissions: '0600'
    content: |
      YSB7eyAuTmFtZSB9fSBi
-   path: /etc/motd
    append: true
    content: |
      hello
        indented
-   path: /run/kubeadm/kubeadm-join-config.yaml
    owner: root:root
    permissions: '0640'
    content: |
      ---
      nodeRegistration:
        name: '{{ ds.meta_data.local_hostname }}'
        kubeletExtraArgs:
        - name: provider-id
          value: CLOISTER_PROVIDER_ID
-   path: /run/cluster-api/placeholder
    owner: root:root
    permissions: '0640'
    content: "This placeholder file is used to create the /run/cluster-api sub directory"
bootcmd:
  - "echo \"early\""
runcmd:
  - "echo 'it''s' \"$HOME\" && true"
  - [sh, -c, "echo $0 'x'"]
  - kubeadm join --config /run/kubeadm/kubeadm-join-config.yaml  && echo success > /run/cluster-api/bootstrap-success.complete
users:
  - name: cloister
    groups: wheel, docker
    sudo: ALL=(ALL) NOPASSWD:ALL
    shell: /bin/bash
    ssh_authorized_keys:
      - ssh-ed25519 AAAA one
      - ssh-ed25519 BBBB two
`

func TestParseCABPK(t *testing.T) {
	c, err := Parse([]byte(cabpk))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Files) != 4 {
		t.Fatalf("got %d files", len(c.Files))
	}
	// A template of another program inside a file is not Jinja for us.
	if f := c.Files[0]; string(f.Content) != "a {{ .Name }} b" || f.Mode != 0o600 || f.Owner != "root:root" || f.Append {
		t.Errorf("encoded file: %+v %q", f, f.Content)
	}
	if f := c.Files[1]; string(f.Content) != "hello\n  indented\n" || f.Mode != 0o644 || f.Owner != "" || !f.Append {
		t.Errorf("appended file: %+v %q", f, f.Content)
	}
	if !strings.Contains(string(c.Files[2].Content), "name: 'CLOISTER_NODE_NAME'") {
		t.Errorf("the host name expression is not the placeholder: %s", c.Files[2].Content)
	}
	want := []Command{
		{Shell: `echo 'it''s' "$HOME" && true`},
		{Args: []string{"sh", "-c", "echo $0 'x'"}},
		{Shell: "kubeadm join --config /run/kubeadm/kubeadm-join-config.yaml  && echo success > /run/cluster-api/bootstrap-success.complete"},
	}
	if !reflect.DeepEqual(c.RunCommands, want) {
		t.Errorf("runcmd: %#v", c.RunCommands)
	}
	if !reflect.DeepEqual(c.BootCommands, []Command{{Shell: `echo "early"`}}) {
		t.Errorf("bootcmd: %#v", c.BootCommands)
	}
	if u := c.Users[0]; u.Name != "cloister" || !reflect.DeepEqual(u.Groups, []string{"wheel", "docker"}) || !reflect.DeepEqual(u.Sudo, []string{"ALL=(ALL) NOPASSWD:ALL"}) {
		t.Errorf("user: %+v", u)
	}
	if got := c.SSHAuthorizedKeys(); len(got) != 2 {
		t.Errorf("keys: %v", got)
	}

	r := c.Replace("cloister://pod/demo/n1", "n1")
	text := string(r.Files[2].Content)
	if !strings.Contains(text, "name: 'n1'") || !strings.Contains(text, "value: cloister://pod/demo/n1") {
		t.Errorf("placeholders not replaced: %s", text)
	}
	if strings.Contains(string(c.Files[2].Content), "cloister://") {
		t.Error("Replace changed the original")
	}
}

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestEncodings(t *testing.T) {
	binary := "\x00\xff\xfe\n'\"$\\"
	b64 := base64.StdEncoding.EncodeToString
	zipped := gz(t, binary)
	for name, f := range map[string]string{
		"b64":         "encoding: b64, content: " + b64([]byte(binary)),
		"base64":      "encoding: base64, content: \"" + b64([]byte(binary))[:4] + "\\n" + b64([]byte(binary))[4:] + "\"",
		"gz+b64":      "encoding: gz+b64, content: " + b64(zipped),
		"gzip+base64": "encoding: GZIP+BASE64, content: " + b64(zipped),
		"gzip":        "encoding: gzip, content: !!binary " + b64(zipped),
		"yaml binary": "content: !!binary " + b64([]byte(binary)),
	} {
		t.Run(name, func(t *testing.T) {
			c, err := Parse([]byte("#cloud-config\nwrite_files:\n- {path: /x, " + f + "}\n"))
			if err != nil {
				t.Fatal(err)
			}
			if string(c.Files[0].Content) != binary {
				t.Errorf("got %q", c.Files[0].Content)
			}
		})
	}
}

func TestPermissions(t *testing.T) {
	for in, want := range map[string]uint32{"'0640'": 0o640, "0640": 0o640, "0o755": 0o755, "'4755'": 0o4755, "\"\"": 0o644, "null": 0o644} {
		c, err := Parse([]byte("#cloud-config\nwrite_files: [{path: /x, permissions: " + in + "}]"))
		if err != nil {
			t.Errorf("%s: %v", in, err)
		} else if got := uint32(c.Files[0].Mode); got != want {
			t.Errorf("%s: got %o, want %o", in, got, want)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	bomb := base64.StdEncoding.EncodeToString(gz(t, strings.Repeat("0", maxFile+1)))
	for name, tc := range map[string]struct{ in, want string }{
		"ignition":         {`{"ignition":{}}`, "not a cloud-config"},
		"jinja only":       {"## template: jinja\nruncmd: []", "not a cloud-config"},
		"not yaml":         {"#cloud-config\na: [", "not valid YAML"},
		"relative path":    {"#cloud-config\nwrite_files: [{path: etc/x}]", "not absolute"},
		"bad mode":         {"#cloud-config\nwrite_files: [{path: /x, permissions: rwx}]", "octal"},
		"bad base64":       {"#cloud-config\nwrite_files: [{path: /x, encoding: b64, content: '%%'}]", "not base64"},
		"bad gzip":         {"#cloud-config\nwrite_files: [{path: /x, encoding: gz+b64, content: aGk=}]", "not gzip"},
		"unknown encoding": {"#cloud-config\nwrite_files: [{path: /x, encoding: rot13, content: a}]", "unknown"},
		"bomb":             {"#cloud-config\nwrite_files: [{path: /x, encoding: gz+b64, content: " + bomb + "}]", "larger than"},
		"runcmd text":      {"#cloud-config\nruncmd: reboot", "must be a list"},
		"runcmd map":       {"#cloud-config\nruncmd: [{a: b}]", "neither"},
		"user name":        {"#cloud-config\nusers: [{name: 'a; reboot'}]", "not a user name"},
		"group name":       {"#cloud-config\nusers: [{name: a, groups: 'x y'}]", "not a group name"},
		"unknown user key": {"#cloud-config\nusers: [{name: a, uid: 0}]", `user 1: the key "uid"`},
		"plain password":   {"#cloud-config\nusers: [{name: a, plain_text_passwd: x}]", `the key "plain_text_passwd"`},
		"unknown file key": {"#cloud-config\nwrite_files: [{path: /a}, {path: /x, defer: true}]", `file 2: the key "defer"`},
		"inactive days":    {"#cloud-config\nusers: [{name: a, inactive: '5'}]", "user 1"},
		"lock in words":    {"#cloud-config\nusers: [{name: a, lock_passwd: never}]", "user 1"},
		"expires some day": {"#cloud-config\nusers: [{name: a, expiredate: tomorrow}]", "not a day"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.in))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

// What Cluster API writes from lockPassword and inactive. Without a word the password is locked, as with cloud-init.
func TestUsersLockedAndInactive(t *testing.T) {
	for in, want := range map[string]User{
		`{name: u, passwd: $6$h}`:                                    {LockPassword: true},
		`{name: u, passwd: $6$h, lock_passwd: true}`:                 {LockPassword: true},
		`{name: u, passwd: $6$h, lock_passwd: false}`:                {},
		`{name: u, inactive: true}`:                                  {LockPassword: true, ExpireDate: AlreadyExpired},
		`{name: u, inactive: false}`:                                 {LockPassword: true},
		`{name: u, lock_passwd: false, inactive: true}`:              {ExpireDate: AlreadyExpired},
		`{name: u, expiredate: 2030-12-31}`:                          {LockPassword: true, ExpireDate: "2030-12-31"},
		`{name: u, expiredate: '2030-12-31'}`:                        {LockPassword: true, ExpireDate: "2030-12-31"},
		`{name: u, expiredate: 2030-12-31, inactive: true}`:          {LockPassword: true, ExpireDate: AlreadyExpired},
		`{name: u, lock_passwd: null, inactive: null, passwd: null}`: {LockPassword: true},
	} {
		c, err := Parse([]byte("#cloud-config\nusers: [" + in + "]\n"))
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if got := c.Users[0]; got.LockPassword != want.LockPassword || got.ExpireDate != want.ExpireDate {
			t.Errorf("%s: locked %v, expires %q", in, got.LockPassword, got.ExpireDate)
		}
	}
}

func TestEmptySections(t *testing.T) {
	c, err := Parse([]byte("#cloud-config\r\nwrite_files:\r\nruncmd:\r\nusers: [default]\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Files)+len(c.RunCommands)+len(c.Users)+len(c.Other) != 0 {
		t.Errorf("got %+v", c)
	}
}
