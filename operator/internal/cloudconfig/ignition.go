package cloudconfig

import (
	"encoding/base64"
	"encoding/json"
)

const (
	// ScriptPath is where an Ignition node keeps the bootstrap script until it has run.
	ScriptPath = "/var/lib/cloister/bootstrap.sh"
	// DonePath exists once the bootstrap script succeeded.
	DonePath = "/var/lib/cloister/bootstrap.done"
	// UnitName is the systemd unit that runs the script.
	UnitName = "cloister-bootstrap.service"
)

// ResetBeforeJoin is a line for the [Service] part of a unit that runs the bootstrap script again after a failure.
// A join that failed halfway leaves files that kubeadm refuses to write over, so every later try would fail in its
// first second. The line's own failure does not count: there may be no kubeadm yet.
const ResetBeforeJoin = `ExecStartPre=-/bin/bash -c '[ ! -e /etc/kubernetes/pki/ca.crt ] || kubeadm reset --force'`

// unit runs the script once the network is up, and again every 30 seconds until it succeeds: a package mirror or an
// API server that does not answer yet is no reason to walk to the machine. The script holds a token, so it goes away
// after the success.
const unit = `[Unit]
Description=Join the hosted cluster (Cloister)
Wants=network-online.target
After=network-online.target
ConditionPathExists=!` + DonePath + `
StartLimitIntervalSec=0

[Service]
Type=oneshot
RemainAfterExit=yes
` + ResetBeforeJoin + `
ExecStart=/bin/bash ` + ScriptPath + `
ExecStartPost=/bin/touch ` + DonePath + `
ExecStartPost=/bin/rm -f ` + ScriptPath + `
Restart=on-failure
RestartSec=30

[Install]
WantedBy=multi-user.target
`

// IgnitionOptions are what the cloud-config does not say about the machine.
type IgnitionOptions struct {
	// Hostname of the machine. Empty: the network's.
	Hostname string
	// SSHUser gets SSHAuthorizedKeys. Empty: core.
	SSHUser           string
	SSHAuthorizedKeys []string
	// WithoutUnit leaves out the systemd unit: the caller has one of its own that runs ScriptPath, for instance
	// after a reboot.
	WithoutUnit bool
}

type ignition struct {
	Ignition ignVersion  `json:"ignition"`
	Passwd   *ignPasswd  `json:"passwd,omitempty"`
	Storage  ignStorage  `json:"storage"`
	Systemd  *ignSystemd `json:"systemd,omitempty"`
}

type ignVersion struct {
	Version string `json:"version"`
}

type ignPasswd struct {
	Users []ignUser `json:"users"`
}

type ignUser struct {
	Name              string   `json:"name"`
	SSHAuthorizedKeys []string `json:"sshAuthorizedKeys"`
}

type ignStorage struct {
	Files []ignFile `json:"files"`
}

type ignFile struct {
	Path      string      `json:"path"`
	Mode      int         `json:"mode"`
	Overwrite bool        `json:"overwrite"`
	Contents  ignContents `json:"contents"`
}

type ignContents struct {
	Source string `json:"source"`
}

type ignSystemd struct {
	Units []ignUnit `json:"units"`
}

type ignUnit struct {
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	Contents string `json:"contents"`
}

// Ignition renders the config as Ignition v3.4 JSON for Fedora CoreOS.
//
// The files, users and commands all travel in one script that a systemd unit runs, instead of as Ignition files:
// kubeadm's files go under /run, which Ignition cannot fill, and an Ignition error stops the machine before anybody
// can sign in, while a failed unit leaves a machine to look at (journalctl -u cloister-bootstrap).
func (c *Config) Ignition(o IgnitionOptions) ([]byte, error) {
	script, err := c.Script()
	if err != nil {
		return nil, err
	}
	out := ignition{
		Ignition: ignVersion{Version: "3.4.0"},
		Storage:  ignStorage{Files: []ignFile{ignitionFile(ScriptPath, 0o700, script)}},
	}
	if !o.WithoutUnit {
		out.Systemd = &ignSystemd{Units: []ignUnit{{Name: UnitName, Enabled: true, Contents: unit}}}
	}
	if o.Hostname != "" {
		out.Storage.Files = append(out.Storage.Files, ignitionFile("/etc/hostname", 0o644, []byte(o.Hostname+"\n")))
	}
	if len(o.SSHAuthorizedKeys) > 0 {
		user := o.SSHUser
		if user == "" {
			user = "core"
		}
		out.Passwd = &ignPasswd{Users: []ignUser{{Name: user, SSHAuthorizedKeys: o.SSHAuthorizedKeys}}}
	}
	return json.Marshal(out)
}

func ignitionFile(path string, mode int, content []byte) ignFile {
	return ignFile{Path: path, Mode: mode, Overwrite: true, Contents: ignContents{
		Source: "data:;base64," + base64.StdEncoding.EncodeToString(content),
	}}
}
