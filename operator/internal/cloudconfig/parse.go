package cloudconfig

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// maxFile bounds a decompressed file: bootstrap data comes from a Secret, so 16 MiB is far more than it can need,
// and a compressed bomb stops here.
const maxFile = 16 << 20

// defaultMode is cloud-init's.
const defaultMode fs.FileMode = 0o644

var (
	jinjaHeader = regexp.MustCompile(`(?i)^##\s*template:\s*jinja\s*$`)
	// hostnameExpr are the instance-data names of the host name that kubeadm configurations use.
	hostnameExpr = regexp.MustCompile(`\{\{-?\s*(?:ds\.meta_data\.(?:local_)?hostname|v1\.local_hostname|local_hostname)\s*-?\}\}`)
)

type rawFile struct {
	Path        string    `yaml:"path"`
	Content     string    `yaml:"content"`
	Encoding    string    `yaml:"encoding"`
	Owner       string    `yaml:"owner"`
	Permissions yaml.Node `yaml:"permissions"`
	Append      bool      `yaml:"append"`
}

type rawUser struct {
	Name              string    `yaml:"name"`
	Gecos             string    `yaml:"gecos"`
	HomeDir           string    `yaml:"homedir"`
	Shell             string    `yaml:"shell"`
	PrimaryGroup      string    `yaml:"primary_group"`
	Passwd            string    `yaml:"passwd"`
	Groups            yaml.Node `yaml:"groups"`
	Sudo              yaml.Node `yaml:"sudo"`
	SSHAuthorizedKeys []string  `yaml:"ssh_authorized_keys"`
	LockPasswd        *bool     `yaml:"lock_passwd"`
	Inactive          *bool     `yaml:"inactive"`
	ExpireDate        string    `yaml:"expiredate"`
}

// knownKeys refuses a key that the struct a mapping is read into has no field for: the YAML reader would drop it
// without a word, and with it something the node was meant to do or to forbid.
func knownKeys(node *yaml.Node, into any) error {
	if node.Kind != yaml.MappingNode {
		return nil // reading it says what is wrong
	}
	t := reflect.TypeOf(into)
	known := map[string]bool{}
	for i := range t.NumField() {
		known[t.Field(i).Tag.Get("yaml")] = true
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if key := node.Content[i].Value; !known[key] {
			return fmt.Errorf("the key %q is not one Cloister carries out. Leave it out, or do it with a command", key)
		}
	}
	return nil
}

// Parse reads a cloud-config. With the Jinja header, expressions for the host name become the node name's
// placeholder; other expressions stay as they are.
func Parse(data []byte) (*Config, error) {
	text, err := checkHeader(data)
	if err != nil {
		return nil, err
	}
	doc := map[string]yaml.Node{}
	if err := yaml.Unmarshal(text, &doc); err != nil {
		return nil, fmt.Errorf("the bootstrap data is not valid YAML: %w", err)
	}
	c := &Config{}
	for key, node := range doc {
		if node.Tag == "!!null" {
			continue // "runcmd:" with nothing under it
		}
		switch key {
		case "write_files":
			c.Files, err = parseFiles(node)
		case "bootcmd":
			c.BootCommands, err = parseCommands(node)
		case "runcmd":
			c.RunCommands, err = parseCommands(node)
		case "users":
			c.Users, err = parseUsers(node)
		default:
			var v any
			if err = node.Decode(&v); err == nil {
				if c.Other == nil {
					c.Other = map[string]any{}
				}
				c.Other[key] = v
			}
		}
		if err != nil {
			return nil, fmt.Errorf("bootstrap data, %s: %w", key, err)
		}
	}
	return c, nil
}

// checkHeader wants "#cloud-config" as the first line, after an optional Jinja header, and resolves the latter.
func checkHeader(data []byte) ([]byte, error) {
	rest := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	first, after, _ := bytes.Cut(rest, []byte("\n"))
	jinja := jinjaHeader.Match(bytes.TrimSpace(first))
	if jinja {
		rest = after
		first, _, _ = bytes.Cut(rest, []byte("\n"))
	}
	if string(bytes.TrimSpace(first)) != "#cloud-config" {
		return nil, errors.New(`the bootstrap data is not a cloud-config: its first line must be "#cloud-config" (set format: cloud-config in the KubeadmConfigTemplate)`)
	}
	if jinja {
		rest = hostnameExpr.ReplaceAll(rest, []byte(PlaceholderNodeName))
	}
	return rest, nil
}

func parseFiles(node yaml.Node) ([]File, error) {
	var raws []rawFile
	if err := node.Decode(&raws); err != nil {
		return nil, err
	}
	for i, item := range node.Content {
		if err := knownKeys(item, rawFile{}); err != nil {
			return nil, fmt.Errorf("file %d: %w", i+1, err)
		}
	}
	var out []File
	for i, r := range raws {
		if !path.IsAbs(r.Path) || strings.ContainsRune(r.Path, 0) {
			return nil, fmt.Errorf("file %d: the path %q is not absolute", i+1, r.Path)
		}
		f := File{Path: path.Clean(r.Path), Owner: r.Owner, Append: r.Append, Mode: defaultMode}
		if r.Permissions.Value != "" && r.Permissions.Tag != "!!null" {
			m, err := strconv.ParseUint(strings.TrimPrefix(r.Permissions.Value, "0o"), 8, 12)
			if err != nil {
				return nil, fmt.Errorf("file %s: permissions %q are not an octal mode like 0644", r.Path, r.Permissions.Value)
			}
			f.Mode = fs.FileMode(m)
		}
		content, err := decode(r.Content, r.Encoding)
		if err != nil {
			return nil, fmt.Errorf("file %s: %w", r.Path, err)
		}
		f.Content = content
		out = append(out, f)
	}
	return out, nil
}

// decode undoes cloud-init's encodings. Unknown ones are an error: cloud-init would write the text as it is, and a
// node with an encoded file where a program expects a key fails far from the cause.
func decode(content, encoding string) ([]byte, error) {
	var gz, b64 bool
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "text/plain":
	case "b64", "base64":
		b64 = true
	case "gz", "gzip":
		gz = true
	case "gz+b64", "gz+base64", "gzip+b64", "gzip+base64":
		gz, b64 = true, true
	default:
		return nil, fmt.Errorf("the encoding %q is unknown", encoding)
	}
	data := []byte(content)
	if b64 {
		d, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(content), ""))
		if err != nil {
			return nil, fmt.Errorf("the content is not base64: %w", err)
		}
		data = d
	}
	if gz {
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("the content is not gzip: %w", err)
		}
		d, err := io.ReadAll(io.LimitReader(zr, maxFile+1))
		if err != nil {
			return nil, fmt.Errorf("the gzip content is damaged: %w", err)
		}
		if len(d) > maxFile {
			return nil, fmt.Errorf("the content is larger than %d MiB when decompressed", maxFile>>20)
		}
		data = d
	}
	return data, nil
}

func parseCommands(node yaml.Node) ([]Command, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, errors.New("it must be a list")
	}
	var out []Command
	for i, item := range node.Content {
		switch item.Kind {
		case yaml.ScalarNode:
			out = append(out, Command{Shell: item.Value})
		case yaml.SequenceNode:
			var args []string
			if err := item.Decode(&args); err != nil || len(args) == 0 {
				return nil, fmt.Errorf("command %d is not a list of words", i+1)
			}
			out = append(out, Command{Args: args})
		default:
			return nil, fmt.Errorf("command %d is neither a string nor a list", i+1)
		}
	}
	return out, nil
}

// userName is what useradd and groupadd accept.
var userName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

var expireDate = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

func parseUsers(node yaml.Node) ([]User, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, errors.New("it must be a list")
	}
	var out []User
	for i, item := range node.Content {
		if item.Kind == yaml.ScalarNode && item.Value == "default" {
			continue // the image's own account, which exists already
		}
		var r rawUser
		if err := item.Decode(&r); err != nil {
			return nil, fmt.Errorf("user %d: %w", i+1, err)
		}
		if err := knownKeys(item, r); err != nil {
			return nil, fmt.Errorf("user %d: %w", i+1, err)
		}
		if !userName.MatchString(r.Name) {
			return nil, fmt.Errorf("user %d: %q is not a user name", i+1, r.Name)
		}
		groups, err := stringOrList(r.Groups, true)
		if err != nil {
			return nil, fmt.Errorf("user %s, groups: %w", r.Name, err)
		}
		sudo, err := stringOrList(r.Sudo, false)
		if err != nil {
			return nil, fmt.Errorf("user %s, sudo: %w", r.Name, err)
		}
		for _, g := range append([]string{r.PrimaryGroup}, groups...) {
			if g != "" && !userName.MatchString(g) {
				return nil, fmt.Errorf("user %s: %q is not a group name", r.Name, g)
			}
		}
		expires := r.ExpireDate
		if expires != "" && !expireDate.MatchString(expires) {
			return nil, fmt.Errorf("user %s: expiredate %q is not a day like 2030-12-31", r.Name, expires)
		}
		if r.Inactive != nil && *r.Inactive {
			expires = AlreadyExpired
		}
		out = append(out, User{
			Name: r.Name, Gecos: r.Gecos, HomeDir: r.HomeDir, Shell: r.Shell, PrimaryGroup: r.PrimaryGroup,
			PasswordHash: r.Passwd, Groups: groups, Sudo: sudo, SSHAuthorizedKeys: r.SSHAuthorizedKeys,
			// As cloud-init: the password is locked unless the data says otherwise.
			LockPassword: r.LockPasswd == nil || *r.LockPasswd, ExpireDate: expires,
		})
	}
	return out, nil
}

// stringOrList reads a value cloud-init accepts as a string (with commas for groups) or as a list. false and null
// mean none.
func stringOrList(node yaml.Node, commas bool) ([]string, error) {
	switch {
	case node.Kind == 0 || node.Tag == "!!null" || node.Tag == "!!bool":
		return nil, nil
	case node.Kind == yaml.ScalarNode && !commas:
		return []string{node.Value}, nil
	case node.Kind == yaml.ScalarNode:
		var out []string
		for _, s := range strings.Split(node.Value, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out, nil
	}
	var out []string
	err := node.Decode(&out)
	return out, err
}
