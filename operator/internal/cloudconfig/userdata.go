package cloudconfig

import (
	"encoding/base64"
	"fmt"
	"maps"

	"go.yaml.in/yaml/v3"
)

// UserData renders the config as a plain cloud-config, for nodes with cloud-init. There is no Jinja header: what it
// says is final, so braces in a file (a containerd template, say) reach the node as they are.
func (c *Config) UserData() ([]byte, error) {
	doc := map[string]any{}
	maps.Copy(doc, c.Other)
	if len(c.Files) > 0 {
		var files []map[string]any
		for _, f := range c.Files {
			e := map[string]any{"path": f.Path, "permissions": fmt.Sprintf("%04o", uint32(f.Mode)),
				"encoding": "b64", "content": base64.StdEncoding.EncodeToString(f.Content)}
			if f.Owner != "" {
				e["owner"] = f.Owner
			}
			if f.Append {
				e["append"] = true
			}
			files = append(files, e)
		}
		doc["write_files"] = files
	}
	if len(c.BootCommands) > 0 {
		doc["bootcmd"] = commandList(c.BootCommands)
	}
	if len(c.RunCommands) > 0 {
		doc["runcmd"] = commandList(c.RunCommands)
	}
	if len(c.Users) > 0 {
		doc["users"] = userList(c.Users)
	}
	body, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("cannot write the cloud-config: %w", err)
	}
	return append([]byte("#cloud-config\n"), body...), nil
}

func commandList(in []Command) []any {
	out := make([]any, len(in))
	for i, c := range in {
		if len(c.Args) > 0 {
			out[i] = c.Args
		} else {
			out[i] = c.Shell
		}
	}
	return out
}

func userList(in []User) []any {
	// "default" keeps the image's own account, which other cloud-init modules expect.
	out := []any{"default"}
	for _, u := range in {
		// Said every time, so that it does not hang on what a version of cloud-init takes when nothing is said.
		e := map[string]any{"name": u.Name, "lock_passwd": u.LockPassword}
		for k, v := range map[string]string{"gecos": u.Gecos, "homedir": u.HomeDir, "shell": u.Shell,
			"primary_group": u.PrimaryGroup, "passwd": u.PasswordHash, "expiredate": u.ExpireDate} {
			if v != "" {
				e[k] = v
			}
		}
		for k, v := range map[string][]string{"groups": u.Groups, "sudo": u.Sudo, "ssh_authorized_keys": u.SSHAuthorizedKeys} {
			if len(v) > 0 {
				e[k] = v
			}
		}
		out = append(out, e)
	}
	return out
}
