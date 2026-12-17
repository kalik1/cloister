// Package liveconfig makes the Ignition config of the live system on a boot media: it fetches the Cloister agent
// from the boot server and runs it. The live system runs from memory and writes to no disk of the machine.
package liveconfig

import (
	_ "embed"
	"encoding/json"
	"strings"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/ignition"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

const (
	caPath    = "/etc/cloister/boot-ca.crt"
	agentPath = "/usr/local/bin/cloister"
	fetchPath = "/usr/local/bin/cloister-fetch-agent"
)

//go:embed fetch-agent.sh
var fetchScript string

// The agent writes to the screen too: a person in front of a machine without a network must see what it waits for.
const agentUnit = `[Unit]
Description=Cloister agent: puts this machine in the inventory
Wants=network-online.target
After=network-online.target
StartLimitIntervalSec=0

[Service]
ExecStartPre=` + fetchPath + `
ExecStart=` + agentPath + ` agent --config ` + protocol.AgentConfigPath + `
Restart=always
RestartSec=10
TimeoutStartSec=30min
StandardOutput=journal+console
StandardError=journal+console

[Install]
WantedBy=multi-user.target
`

// Options of a live system.
type Options struct {
	// BootURL is the boot server's HTTPS address.
	BootURL string
	// CA is the boot server's CA certificate in PEM.
	CA []byte
	// Token enrols the machine.
	Token string
	Media *v1alpha1.BootMedia
}

// Render makes the config.
func Render(o Options) ([]byte, error) {
	agent, err := json.Marshal(protocol.AgentConfig{URL: o.BootURL, CAFile: caPath, Token: o.Token})
	if err != nil {
		return nil, err
	}
	c := ignition.New()
	c.AddFile(protocol.AgentConfigPath, 0o600, string(agent))
	c.AddFile(caPath, 0o644, string(o.CA))
	c.AddFile(fetchPath, 0o755, strings.NewReplacer(
		"@URL@", o.BootURL+protocol.PathBinary, "@CA@", caPath, "@AGENT@", agentPath).Replace(fetchScript))
	c.AddUnit("cloister-agent.service", agentUnit)
	c.Authorize("core", o.Media.Spec.SSHAuthorizedKeys)
	if err := c.AddNetwork(o.Media.Spec.Network); err != nil {
		return nil, err
	}
	return c.JSON()
}
