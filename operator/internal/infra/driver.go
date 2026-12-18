// Package infra is Cloister's Cluster API infrastructure and control-plane provider. Its controllers speak the
// Cluster API contract (v1beta2) for CloisterCluster, CloisterControlPlane and CloisterMachine; a Driver makes the
// node itself: a virtual machine, a pod or a physical machine.
package infra

import (
	"context"
	"time"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/cloudconfig"
)

// Machine is what a driver gets to make a node.
type Machine struct {
	Cluster, Pool string
	// Name is the CloisterMachine's. The node's workload has it too.
	Name              string
	NodesNamespace    string
	KubernetesVersion string // vX.Y.Z
	// Parameters is the JSON of the pool's parameters.
	Parameters []byte
	// Bootstrap is the parsed bootstrap data, with its placeholders still in it.
	Bootstrap         *cloudconfig.Config
	BootstrapRaw      []byte
	SSHAuthorizedKeys []string
	Object            *infrav1.CloisterMachine
}

// ProviderID is the node's identity for Cluster API: cloister://<driver>/<cluster>/<machine>.
func (m Machine) ProviderID() string {
	return "cloister://" + m.Object.Spec.Driver + "/" + m.Cluster + "/" + m.Name
}

// State is what a driver found.
type State struct {
	// Provisioned: the machine exists and runs (it may not have joined yet).
	Provisioned bool
	Addresses   []infrav1.MachineAddress
	// Workload is Kind/namespace/name of what runs the node.
	Workload string
	// Reason (CamelCase) and Message explain a machine that is not provisioned.
	Reason, Message string
	// Failed: waiting does not help, and another machine would end the same way: the pool or the host must change.
	Failed bool
	// Lost: the node's disk, or what it needs to start again, is gone. Only a new machine helps, and Cluster API is
	// made to bring one.
	Lost         bool
	RequeueAfter time.Duration
}

// Driver makes and removes nodes. Both methods run again and again: they must be idempotent.
type Driver interface {
	Ensure(ctx context.Context, m Machine) (State, error)
	// Delete gets a Machine without bootstrap data. It returns done once nothing of the node is left.
	Delete(ctx context.Context, m Machine) (done bool, err error)
}
