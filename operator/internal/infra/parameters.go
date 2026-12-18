package infra

import (
	"encoding/json"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// vmParameters are spec.parameters of a pool of virtual machines.
type vmParameters struct {
	Cores            int64  `json:"cores"`
	Memory           string `json:"memory"`
	DiskSize         string `json:"diskSize"`
	StorageClassName string `json:"storageClassName"`
	VolumeMode       string `json:"volumeMode"`
	Image            string `json:"image"`
	// Network is empty for the pod network, or a NetworkAttachmentDefinition that the HostedCluster allows.
	Network          string `json:"network"`
	CPUModel         string `json:"cpuModel"`
	DedicatedCPU     bool   `json:"dedicatedCPU"`
	EvictionStrategy string `json:"evictionStrategy"`

	memory, disk resource.Quantity
}

// podParameters are spec.parameters of a pool of pods.
type podParameters struct {
	CPU              string `json:"cpu"`
	Memory           string `json:"memory"`
	DiskSize         string `json:"diskSize"`
	StorageClassName string `json:"storageClassName"`
	// RuntimeClassName is empty for the default runtime, or a RuntimeClass that the HostedCluster allows.
	RuntimeClassName string `json:"runtimeClassName"`
	Image            string `json:"image"`

	cpu, memory, disk resource.Quantity
}

const (
	evictNone    = "None"
	evictMigrate = "LiveMigrate"
)

func parseVMParameters(raw []byte) (vmParameters, error) {
	p := vmParameters{Cores: 2, Memory: "4Gi", DiskSize: "20Gi", Image: "quay.io/containerdisks/ubuntu:24.04", EvictionStrategy: evictNone}
	if err := unmarshal(raw, &p); err != nil {
		return p, err
	}
	if p.Cores < 1 {
		return p, invalidf("cores is %d: give a node at least 1", p.Cores)
	}
	if p.VolumeMode != "" && p.VolumeMode != string(corev1.PersistentVolumeBlock) && p.VolumeMode != string(corev1.PersistentVolumeFilesystem) {
		return p, invalidf("volumeMode %q is neither Filesystem nor Block", p.VolumeMode)
	}
	if p.Network != "" && !networkRef.MatchString(p.Network) {
		return p, invalidf("network %q is not namespace/name of a NetworkAttachmentDefinition", p.Network)
	}
	switch p.EvictionStrategy {
	case "":
		p.EvictionStrategy = evictNone
	case evictNone:
	case evictMigrate:
		if p.Network == "" {
			return p, invalidf("evictionStrategy LiveMigrate needs a network: on the pod network a migrated node would get another address and leave its cluster")
		}
	default:
		return p, invalidf("evictionStrategy %q is neither None nor LiveMigrate", p.EvictionStrategy)
	}
	var err error
	if p.memory, err = size("memory", p.Memory, "1Gi"); err != nil {
		return p, err
	}
	p.disk, err = size("diskSize", p.DiskSize, "8Gi")
	return p, err
}

func parsePodParameters(raw []byte) (podParameters, error) {
	p := podParameters{CPU: "2", Memory: "4Gi", DiskSize: "20Gi"}
	if err := unmarshal(raw, &p); err != nil {
		return p, err
	}
	var err error
	if p.cpu, err = size("cpu", p.CPU, "500m"); err != nil {
		return p, err
	}
	if p.memory, err = size("memory", p.Memory, "1Gi"); err != nil {
		return p, err
	}
	p.disk, err = size("diskSize", p.DiskSize, "5Gi")
	return p, err
}

func unmarshal(raw []byte, into any) error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return invalidf("the pool's parameters cannot be read: %v", err)
	}
	return nil
}

// size reads a quantity and refuses one too small for a node that has to start a kubelet and its add-ons.
func size(name, value, least string) (resource.Quantity, error) {
	q, err := resource.ParseQuantity(value)
	if err != nil {
		return q, invalidf("%s %q is not a quantity like %s", name, value, least)
	}
	if q.Cmp(resource.MustParse(least)) < 0 {
		return q, invalidf("%s is %s: a node needs at least %s", name, value, least)
	}
	return q, nil
}
