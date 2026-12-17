package metal

import (
	"encoding/json"
	"fmt"
	"regexp"

	"k8s.io/apimachinery/pkg/api/resource"
)

// parameters are spec.parameters of a pool of physical machines.
type parameters struct {
	HostSelector map[string]string `json:"hostSelector"`
	MinCPUs      int32             `json:"minCPUs"`
	MinMemory    string            `json:"minMemory"`
	SSHUser      string            `json:"sshUser"`
	// InstallDisk of every machine of the pool. Empty: the Host's choice.
	InstallDisk string `json:"installDisk"`

	minMemory resource.Quantity
}

var accountName = regexp.MustCompile(`^[a-z_][-a-z0-9_]{0,31}$`)

func parseParameters(raw []byte) (parameters, error) {
	p := parameters{SSHUser: "core"}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return p, fmt.Errorf("the pool's parameters cannot be read: %w", err)
		}
	}
	if p.SSHUser == "" {
		p.SSHUser = "core"
	}
	if !accountName.MatchString(p.SSHUser) {
		return p, fmt.Errorf("sshUser %q is not the name of an account", p.SSHUser)
	}
	if p.MinMemory != "" {
		q, err := resource.ParseQuantity(p.MinMemory)
		if err != nil {
			return p, fmt.Errorf("minMemory %q is not an amount such as 64Gi", p.MinMemory)
		}
		p.minMemory = q
	}
	return p, nil
}
