package infra

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/kalik1/cloister/operator/internal/cloudconfig"
)

const (
	runAlways = "Always"
	runOnce   = "Once"
	// nicName is the node's one network interface in the VM's spec.
	nicName = "default"
	// dataSerial is how the guest finds the data disk of a VM without a volume.
	dataSerial = "cloister-data"
)

// buildVM is a node's VirtualMachine.
//
// The root disk. With a storage class (persistent) the image is imported by CDI into a volume of the wanted size: the
// node keeps its state over a stop, a host reboot or a move, and cloud-init grows the file system to the disk. The
// import uses the host's container runtime (pullMethod node), so the second node on a host does not download the
// image again and the nodes namespace needs no way to a registry. Without a storage class the image is the root disk
// itself, with a layer that lasts as long as the VM runs, and the space for containers is an emptyDisk; such a VM
// runs once, and its node is replaced when it ends.
//
// The network. The interface is a bridge on the pod network: the guest has the pod's own address, which is the one
// its kubelet registers and the other nodes reach. With masquerade every guest would be 10.0.2.2, and the hosted
// cluster's pod network could not tell its nodes apart.
func buildVM(m Machine, p vmParameters, persistent bool) *unstructured.Unstructured {
	labels := anyMap(nodeLabels(m, roleNodeVM))
	root := map[string]any{"name": "root", "containerDisk": map[string]any{"image": p.Image}}
	disks := []any{
		map[string]any{"name": "root", "bootOrder": int64(1), "disk": map[string]any{"bus": "virtio"}},
		map[string]any{"name": "cloudinit", "disk": map[string]any{"bus": "virtio"}},
	}
	volumes := []any{
		map[string]any{"name": "cloudinit", "cloudInitNoCloud": map[string]any{"secretRef": map[string]any{"name": secretName(m)}}},
	}
	run := runOnce
	if persistent {
		run = runAlways
		root = map[string]any{"name": "root", "dataVolume": map[string]any{"name": m.Name}}
	} else {
		disks = append(disks, map[string]any{"name": "data", "serial": dataSerial, "disk": map[string]any{"bus": "virtio"}})
		volumes = append(volumes, map[string]any{"name": "data", "emptyDisk": map[string]any{"capacity": p.disk.String()}})
	}

	cpu := map[string]any{"sockets": int64(1), "cores": p.Cores, "threads": int64(1)}
	if p.CPUModel != "" {
		cpu["model"] = p.CPUModel
	}
	if p.DedicatedCPU {
		cpu["dedicatedCpuPlacement"] = true
	}
	network := map[string]any{"name": nicName, "pod": map[string]any{}}
	if p.Network != "" {
		network = map[string]any{"name": nicName, "multus": map[string]any{"networkName": p.Network}}
	}

	vm := newObject(kindVM, m.NodesNamespace, m.Name)
	vm.SetLabels(nodeLabels(m, roleNodeVM))
	// Hangar shows this text with the VM, so that nobody takes it for one to manage by hand.
	vm.SetAnnotations(map[string]string{
		"description": "Node of the hosted cluster " + m.Cluster + ", pool " + m.Pool + ". Cloister makes, replaces and deletes it.",
	})
	spec := map[string]any{
		"runStrategy": run,
		"template": map[string]any{
			"metadata": map[string]any{"labels": labels},
			"spec": map[string]any{
				"hostname":                      m.Name,
				"evictionStrategy":              p.EvictionStrategy,
				"terminationGracePeriodSeconds": int64(60),
				"domain": map[string]any{
					"cpu":    cpu,
					"memory": map[string]any{"guest": p.memory.String()},
					"devices": map[string]any{
						"disks":      disks,
						"interfaces": []any{map[string]any{"name": nicName, "model": "virtio", "bridge": map[string]any{}}},
						"rng":        map[string]any{},
					},
				},
				"networks": []any{network},
				"volumes":  append([]any{root}, volumes...),
				"topologySpreadConstraints": []any{map[string]any{
					"maxSkew": int64(1), "topologyKey": "kubernetes.io/hostname", "whenUnsatisfiable": "ScheduleAnyway",
					"labelSelector": map[string]any{"matchLabels": anyMap(poolSelector(m))},
				}},
			},
		},
	}
	if persistent {
		spec["dataVolumeTemplates"] = []any{rootDisk(m, p)}
	}
	vm.Object["spec"] = spec
	return vm
}

func rootDisk(m Machine, p vmParameters) map[string]any {
	labels := anyMap(nodeLabels(m, roleNodeVM))
	// A disk that moves with the VM must be usable from two hosts.
	access := "ReadWriteOnce"
	if p.EvictionStrategy == evictMigrate {
		access = "ReadWriteMany"
	}
	storage := map[string]any{
		"accessModes": []any{access},
		"resources":   map[string]any{"requests": map[string]any{"storage": p.disk.String()}},
	}
	if p.StorageClassName != "" {
		storage["storageClassName"] = p.StorageClassName
	}
	if p.VolumeMode != "" {
		storage["volumeMode"] = p.VolumeMode
	}
	return map[string]any{
		"metadata": map[string]any{"name": m.Name, "labels": labels},
		"spec": map[string]any{
			"source":  map[string]any{"registry": map[string]any{"url": "docker://" + p.Image, "pullMethod": "node"}},
			"storage": storage,
		},
	}
}

// dataDiskCommands put the data disk of a VM without a volume under containerd and the kubelet: the image's own file
// system is only a few GB. They run at every boot, before anything is written.
var dataDiskCommands = []cloudconfig.Command{
	{Shell: "blkid /dev/disk/by-id/virtio-" + dataSerial + " || mkfs.ext4 -q -L cloister /dev/disk/by-id/virtio-" + dataSerial},
	{Shell: "mkdir -p /var/lib/cloister-data && mount -L cloister /var/lib/cloister-data"},
	{Shell: "for d in containerd kubelet; do mkdir -p /var/lib/cloister-data/$d /var/lib/$d && mount --bind /var/lib/cloister-data/$d /var/lib/$d; done"},
}

// guestAgentCommand lets KubeVirt see inside the VM and stop it cleanly. A node works without it, so a mirror that
// does not answer must not fail the join.
var guestAgentCommand = cloudconfig.Command{Shell: "command -v qemu-ga >/dev/null || " +
	"{ command -v apt-get >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -q qemu-guest-agent; } || " +
	"{ command -v dnf >/dev/null && dnf install -y -q qemu-guest-agent; }; " +
	"systemctl enable --now qemu-guest-agent || true"}

// vmUserData is the node's cloud-config.
func vmUserData(m Machine, persistent bool) ([]byte, error) {
	cfg := m.Bootstrap.Replace(m.ProviderID(), m.Name)
	if !persistent {
		cfg.BootCommands = append(append([]cloudconfig.Command(nil), dataDiskCommands...), cfg.BootCommands...)
	}
	cfg.RunCommands = append(cfg.RunCommands, guestAgentCommand)
	return cfg.UserData()
}

func anyMap(in map[string]string) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
