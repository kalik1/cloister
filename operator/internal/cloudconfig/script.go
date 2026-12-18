package cloudconfig

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
)

// scriptPrelude defines the helpers. Every command runs in this one shell, like cloud-init's runcmd, so that a
// variable or a directory set by one is there for the next. Unlike cloud-init it stops at the first failure: a
// node that failed to join must not go on as if it had.
const scriptPrelude = `#!/bin/bash
# Made by Cloister from the node's bootstrap data. It holds a join token: keep it readable by root only.
umask 022
export HOME="${HOME:-/root}" PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:${PATH}"

cloister_fail() { echo "cloister: $1" >&2; exit 1; }

# cloister_file <path> <mode> <owner> <replace|append>, content in base64 on standard input.
cloister_file() {
  local tmp
  mkdir -p -- "$(dirname -- "$1")" || cloister_fail "cannot make the directory of $1"
  # The content goes to a private file first, so that a key is never readable by others, not even for a moment.
  tmp="$(mktemp)" || cloister_fail "cannot make a temporary file"
  base64 -d > "$tmp" || cloister_fail "cannot decode $1"
  if [ "$4" = append ]; then
    # Private as well: the file may not exist yet.
    (umask 077; cat -- "$tmp" >> "$1") || cloister_fail "cannot append to $1"
  else
    # A file that is a mount, like /etc/hosts in a pod, cannot be removed: it is rewritten in place.
    rm -f -- "$1" 2>/dev/null
    (umask 077; cat -- "$tmp" > "$1") || cloister_fail "cannot write $1"
  fi
  rm -f -- "$tmp"
  chown "$3" -- "$1" || cloister_fail "cannot give $1 to $3"
  chmod "$2" -- "$1" || cloister_fail "cannot set the mode of $1"
  if command -v restorecon >/dev/null 2>&1; then restorecon -F -- "$1" >/dev/null 2>&1 || true; fi
}

# cloister_run <number> <command>
cloister_run() {
  echo "cloister: command $1" >&2
  cloister_step="$1"
  eval "$2"
  cloister_status=$?
  [ "$cloister_status" -eq 0 ] || cloister_fail "command $cloister_step failed with status $cloister_status"
}
`

// Script renders the config as a bash script to run once, as root: boot commands, users, files, then commands.
func (c *Config) Script() ([]byte, error) {
	if err := c.supported(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString(scriptPrelude)
	step := 0
	run := func(cmds []Command) {
		for _, cmd := range cmds {
			step++
			fmt.Fprintf(&b, "cloister_run %d %s\n", step, quote(cmd.line()))
		}
	}
	run(c.BootCommands)
	for _, u := range c.Users {
		writeUser(&b, u)
	}
	for _, f := range c.Files {
		writeFile(&b, f)
	}
	run(c.RunCommands)
	b.WriteString("echo 'cloister: done' >&2\n")
	return b.Bytes(), nil
}

func (c Command) line() string {
	if len(c.Args) == 0 {
		return c.Shell
	}
	return quoteAll(c.Args)
}

func writeFile(b *bytes.Buffer, f File) {
	owner, how := f.Owner, "replace"
	if owner == "" {
		owner = "root:root"
	}
	if f.Append {
		how = "append"
	}
	// The content is base64, so no line of it can be the end marker.
	fmt.Fprintf(b, "cloister_file %s %04o %s %s <<'CLOISTER_EOF'\n", quote(f.Path), uint32(f.Mode), quote(owner), how)
	enc := base64.StdEncoding.EncodeToString(f.Content)
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\n")
		enc = enc[76:]
	}
	if enc != "" {
		b.WriteString(enc + "\n")
	}
	b.WriteString("CLOISTER_EOF\n")
}

func writeUser(b *bytes.Buffer, u User) {
	name := quote(u.Name)
	groups := u.Groups
	if u.PrimaryGroup != "" {
		groups = append([]string{u.PrimaryGroup}, groups...)
	}
	for _, g := range groups {
		fmt.Fprintf(b, "getent group %[1]s >/dev/null || groupadd %[1]s || cloister_fail %[2]s\n", quote(g), quote("cannot make the group "+g))
	}
	args := []string{"useradd", "--create-home"}
	for _, o := range [][2]string{
		{"--comment", u.Gecos}, {"--home-dir", u.HomeDir}, {"--shell", u.Shell}, {"--gid", u.PrimaryGroup},
		{"--groups", strings.Join(u.Groups, ",")}, {"--password", u.PasswordHash},
	} {
		if o[1] != "" {
			args = append(args, o[0], quote(o[1]))
		}
	}
	fmt.Fprintf(b, "id -u %s >/dev/null 2>&1 || %s %s || cloister_fail %s\n", name, strings.Join(args, " "), name, quote("cannot make the user "+u.Name))
	// After useradd and not as its options: it also holds for an account that was there already, as with cloud-init.
	var shut []string
	if u.LockPassword {
		shut = append(shut, "--lock")
	}
	if u.ExpireDate != "" {
		shut = append(shut, "--expiredate", quote(u.ExpireDate))
	}
	if len(shut) > 0 {
		fmt.Fprintf(b, "usermod %s %s || cloister_fail %s\n", strings.Join(shut, " "), name, quote("cannot close the account "+u.Name+": somebody could sign in who should not"))
	}
	if len(u.SSHAuthorizedKeys) > 0 {
		fmt.Fprintf(b, "cloister_home=\"$(getent passwd %s | cut -d: -f6)\"\n", name)
		b.WriteString("install -d -m 0700 -- \"$cloister_home/.ssh\" || cloister_fail 'cannot make the .ssh directory'\n")
		fmt.Fprintf(b, "printf '%%s\\n' %s > \"$cloister_home/.ssh/authorized_keys\" || cloister_fail 'cannot write the SSH keys'\n", quoteAll(u.SSHAuthorizedKeys))
		fmt.Fprintf(b, "chown -R %s -- \"$cloister_home/.ssh\" || cloister_fail 'cannot give the SSH keys to their user'\n", quote(u.Name+":"))
		b.WriteString("if command -v restorecon >/dev/null 2>&1; then restorecon -R -- \"$cloister_home/.ssh\" >/dev/null 2>&1 || true; fi\n")
	}
	if len(u.Sudo) > 0 {
		var rules strings.Builder
		for _, r := range u.Sudo {
			rules.WriteString(u.Name + " " + r + "\n")
		}
		writeFile(b, File{Path: "/etc/sudoers.d/90-cloister-" + u.Name, Content: []byte(rules.String()), Mode: 0o440})
	}
}

// quote makes one shell word of any string.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func quoteAll(in []string) string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = quote(s)
	}
	return strings.Join(out, " ")
}
