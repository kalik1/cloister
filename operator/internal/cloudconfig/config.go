// Package cloudconfig reads the cloud-config that Cluster API's kubeadm bootstrap provider writes for a node, and
// renders it for nodes without cloud-init: a shell script (nodes that are pods) or an Ignition config (Fedora
// CoreOS). For nodes with cloud-init it writes a plain cloud-config back.
//
// It understands what that provider emits: write_files, bootcmd, runcmd and users. Anything else (ntp, disk_setup,
// mounts...) is kept for cloud-init and refused by the other two, so that nothing is dropped in silence.
package cloudconfig

import (
	"errors"
	"io/fs"
	"sort"
	"strings"
)

const (
	// PlaceholderProviderID stands for the node's provider ID in the bootstrap data.
	PlaceholderProviderID = "CLOISTER_PROVIDER_ID"
	// PlaceholderNodeName stands for the node's name in the bootstrap data.
	PlaceholderNodeName = "CLOISTER_NODE_NAME"
)

// Config is a parsed cloud-config.
type Config struct {
	// Files to write, in order. A later file replaces an earlier one at the same path.
	Files []File
	// BootCommands run before the files are written.
	BootCommands []Command
	// RunCommands run after the files are written, in order.
	RunCommands []Command
	// Users to create.
	Users []User
	// Other holds the cloud-config keys this package does not interpret.
	Other map[string]any
}

// File is one write_files entry, decoded.
type File struct {
	Path    string
	Content []byte
	// Mode holds the permission bits as written, setuid and sticky included (0o4755).
	Mode fs.FileMode
	// Owner is "user:group" or "user". Empty: root.
	Owner  string
	Append bool
}

// Command is a shell line, or a program with its arguments when Args is set.
type Command struct {
	Shell string
	Args  []string
}

// User is one users entry.
type User struct {
	Name              string
	Gecos             string
	HomeDir           string
	Shell             string
	PrimaryGroup      string
	PasswordHash      string
	Groups            []string
	Sudo              []string
	SSHAuthorizedKeys []string
	// LockPassword: nobody signs in with the password, also when there is a hash. Keys still work.
	LockPassword bool
	// ExpireDate is the day (YYYY-MM-DD) from which nobody signs in to the account in any way. Empty: never.
	ExpireDate string
}

// AlreadyExpired is the ExpireDate of an account that the bootstrap data calls inactive. cloud-init itself does
// nothing useful with "inactive: true": depending on its version it ignores the key or fails to make the user.
const AlreadyExpired = "1970-01-02"

// Replace returns a copy with the node's provider ID and name in place of the placeholders, wherever a text is:
// files and their paths, commands, users and the keys left to cloud-init. Parse puts the name's placeholder all over
// the document, so it has to be taken out of all of it.
func (c *Config) Replace(providerID, nodeName string) *Config {
	r := strings.NewReplacer(PlaceholderProviderID, providerID, PlaceholderNodeName, nodeName)
	out := &Config{}
	for _, u := range c.Users {
		u.Gecos, u.HomeDir, u.Shell = r.Replace(u.Gecos), r.Replace(u.HomeDir), r.Replace(u.Shell)
		u.Groups = append([]string(nil), u.Groups...)
		u.Sudo, u.SSHAuthorizedKeys = replaceAll(u.Sudo, r), replaceAll(u.SSHAuthorizedKeys, r)
		out.Users = append(out.Users, u)
	}
	if c.Other != nil {
		out.Other = replaceValue(c.Other, r).(map[string]any)
	}
	for _, f := range c.Files {
		f.Path = r.Replace(f.Path)
		// The replacer works on bytes: binary content without a placeholder comes out unchanged.
		f.Content = []byte(r.Replace(string(f.Content)))
		out.Files = append(out.Files, f)
	}
	out.BootCommands = replaceCommands(c.BootCommands, r)
	out.RunCommands = replaceCommands(c.RunCommands, r)
	return out
}

func replaceCommands(in []Command, r *strings.Replacer) []Command {
	var out []Command
	for _, c := range in {
		out = append(out, Command{Shell: r.Replace(c.Shell), Args: replaceAll(c.Args, r)})
	}
	return out
}

func replaceAll(in []string, r *strings.Replacer) []string {
	var out []string
	for _, s := range in {
		out = append(out, r.Replace(s))
	}
	return out
}

// replaceValue copies what the YAML reader made of a value, with the replacer applied to every text in it, keys
// included.
func replaceValue(v any, r *strings.Replacer) any {
	switch v := v.(type) {
	case string:
		return r.Replace(v)
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = replaceValue(item, r)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[r.Replace(k)] = replaceValue(item, r)
		}
		return out
	case map[any]any:
		out := make(map[any]any, len(v))
		for k, item := range v {
			out[replaceValue(k, r)] = replaceValue(item, r)
		}
		return out
	}
	return v
}

// SSHAuthorizedKeys are the keys of every user, without duplicates.
func (c *Config) SSHAuthorizedKeys() []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range c.Users {
		for _, k := range u.SSHAuthorizedKeys {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// supported reports an error when the config holds keys that only cloud-init can carry out.
func (c *Config) supported() error {
	if len(c.Other) == 0 {
		return nil
	}
	keys := make([]string, 0, len(c.Other))
	for k := range c.Other {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return errors.New("the bootstrap data uses " + strings.Join(keys, ", ") +
		", which needs cloud-init; this node has none. Do it with a file and a command instead")
}
