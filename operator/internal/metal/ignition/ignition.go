// Package ignition writes the Ignition configs (specification 3.4) of the live system and of the installed node.
package ignition

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
)

// Version of the specification.
const Version = "3.4.0"

// Config is the part of the specification Cloister uses.
type Config struct {
	Ignition Header   `json:"ignition"`
	Passwd   *Passwd  `json:"passwd,omitempty"`
	Storage  *Storage `json:"storage,omitempty"`
	Systemd  *Systemd `json:"systemd,omitempty"`
}

// Header names the specification's version.
type Header struct {
	Version string `json:"version"`
}

// Passwd holds the accounts.
type Passwd struct {
	Users []User `json:"users,omitempty"`
}

// User is an account and who may sign in to it.
type User struct {
	Name              string   `json:"name"`
	SSHAuthorizedKeys []string `json:"sshAuthorizedKeys,omitempty"`
}

// Storage holds the files.
type Storage struct {
	Files []File `json:"files,omitempty"`
}

// File is one file with its content in it: nothing is fetched while the machine boots.
type File struct {
	Path      string   `json:"path"`
	Mode      int      `json:"mode"`
	Overwrite bool     `json:"overwrite"`
	Contents  Contents `json:"contents"`
}

// Contents is a data URL.
type Contents struct {
	Source      string `json:"source"`
	Compression string `json:"compression,omitempty"`
}

// Systemd holds the units.
type Systemd struct {
	Units []Unit `json:"units,omitempty"`
}

// Unit is a systemd unit.
type Unit struct {
	Name     string `json:"name"`
	Enabled  *bool  `json:"enabled,omitempty"`
	Mask     bool   `json:"mask,omitempty"`
	Contents string `json:"contents,omitempty"`
}

// New is an empty config.
func New() *Config { return &Config{Ignition: Header{Version: Version}} }

// Parse reads a config, such as the one internal/cloudconfig renders.
func Parse(b []byte) (*Config, error) {
	c := New()
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("read an Ignition config: %w", err)
	}
	return c, nil
}

// AddFile adds a file owned by root.
func (c *Config) AddFile(path string, mode fs.FileMode, content string) {
	if c.Storage == nil {
		c.Storage = &Storage{}
	}
	c.Storage.Files = append(c.Storage.Files, File{
		Path: path, Mode: int(mode.Perm()), Overwrite: true,
		Contents: Contents{Source: "data:;base64," + base64.StdEncoding.EncodeToString([]byte(content))},
	})
}

// AddUnit adds a unit that starts with the machine.
func (c *Config) AddUnit(name, contents string) {
	on := true
	c.unit(Unit{Name: name, Enabled: &on, Contents: contents})
}

// MaskUnit keeps a unit of the system from ever running.
func (c *Config) MaskUnit(name string) { c.unit(Unit{Name: name, Mask: true}) }

func (c *Config) unit(u Unit) {
	if c.Systemd == nil {
		c.Systemd = &Systemd{}
	}
	c.Systemd.Units = append(c.Systemd.Units, u)
}

// Authorize lets the holders of these SSH keys sign in as a user.
func (c *Config) Authorize(user string, keys []string) {
	if len(keys) == 0 {
		return
	}
	if c.Passwd == nil {
		c.Passwd = &Passwd{}
	}
	c.Passwd.Users = append(c.Passwd.Users, User{Name: user, SSHAuthorizedKeys: keys})
}

// JSON renders the config.
func (c *Config) JSON() ([]byte, error) { return json.Marshal(c) }
