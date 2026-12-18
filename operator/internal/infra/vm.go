package infra

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// vmDriver runs nodes as KubeVirt virtual machines.
type vmDriver struct {
	client client.Client
	live   client.Reader
}

// NewVMDriver is the "vm" driver. live reads without a cache (mgr.GetAPIReader()).
func NewVMDriver(c client.Client, live client.Reader) Driver { return &vmDriver{client: c, live: live} }

func vmWorkload(m Machine) string { return kindVM.Kind + "/" + m.NodesNamespace + "/" + m.Name }

// Ensure makes the VM once and from then on only looks at it: a machine is immutable, and a person who stops the VM
// in Hangar to look at it should not have to fight a controller.
func (d *vmDriver) Ensure(ctx context.Context, m Machine) (State, error) {
	p, err := parseVMParameters(m.Parameters)
	if err != nil {
		return State{}, err
	}
	if err := checkName(m); err != nil {
		return State{}, err
	}
	vm := newObject(kindVM, "", "")
	err = d.live.Get(ctx, client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}, vm)
	switch {
	case err == nil:
	case isNoMatch(err):
		return State{Reason: "KubeVirtMissing", Message: "KubeVirt is not installed here: nodes cannot be virtual machines", RequeueAfter: time.Minute}, nil
	case !absent(err):
		return State{}, fmt.Errorf("read the VM: %w", err)
	case ptr.Deref(m.Object.Status.Initialization.Provisioned, false):
		return State{Lost: true, Reason: "WorkloadGone", Message: "The VM was deleted, and the node's disk with it"}, nil
	default:
		if p.Network != "" {
			refusal, err := askCluster(ctx, d.live, m, func(hc *v1.HostedCluster) (err error) {
				p.Network, err = CheckNetwork(hc, p.Network)
				return err
			})
			if err != nil {
				return State{}, err
			}
			if refusal != "" {
				return State{Reason: "NetworkNotAllowed", Message: refusal, RequeueAfter: time.Minute}, nil
			}
		}
		if err := d.create(ctx, m, p); err != nil {
			return State{}, err
		}
		return State{Workload: vmWorkload(m), Reason: "Creating", Message: "The VM was made"}, nil
	}

	vmi := newObject(kindVMI, "", "")
	if err := d.live.Get(ctx, client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}, vmi); absent(err) {
		vmi = nil
	} else if err != nil {
		return State{}, fmt.Errorf("read the running VM: %w", err)
	}
	st := vmState(vm, vmi)
	st.Workload = vmWorkload(m)
	return st, nil
}

func (d *vmDriver) create(ctx context.Context, m Machine, p vmParameters) error {
	if m.Bootstrap == nil {
		return invalidf("the machine has no bootstrap data to start a VM with")
	}
	persistent, err := d.hasStorage(ctx, p)
	if err != nil {
		return err
	}
	data, err := vmUserData(m, persistent)
	if err != nil {
		return err
	}
	secret, err := bootstrapSecret(m, roleNodeVM, map[string][]byte{"userdata": data})
	if err != nil {
		return err
	}
	if _, err := apply(ctx, d.client, secret); err != nil {
		return err
	}
	_, err = apply(ctx, d.client, buildVM(m, p, persistent))
	return err
}

// defaultClass marks the default storage class; the second is KubeVirt's own default for disks of VMs.
var defaultClass = []string{"storageclass.kubernetes.io/is-default-class", "storageclass.kubevirt.io/is-default-virt-class"}

// hasStorage says whether the VM can have a disk on a volume.
func (d *vmDriver) hasStorage(ctx context.Context, p vmParameters) (bool, error) {
	if p.StorageClassName != "" {
		return true, nil // a class that does not exist shows up as a pending disk, with its name
	}
	classes := &storagev1.StorageClassList{}
	if err := d.client.List(ctx, classes); err != nil {
		return false, fmt.Errorf("list the storage classes: %w", err)
	}
	for _, c := range classes.Items {
		for _, a := range defaultClass {
			if c.Annotations[a] == "true" {
				return true, nil
			}
		}
	}
	return false, nil
}

// Delete removes the VM and its bootstrap data. The disk goes with the VM, which owns it.
func (d *vmDriver) Delete(ctx context.Context, m Machine) (bool, error) {
	vmGone, err := remove(ctx, d.client, newObject(kindVM, m.NodesNamespace, m.Name))
	if err != nil {
		return false, err
	}
	secretGone, err := remove(ctx, d.client, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: m.NodesNamespace, Name: secretName(m)}})
	if err != nil {
		return false, err
	}
	err = d.live.Get(ctx, client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}, newObject(kindVMI, "", ""))
	if err != nil && !absent(err) {
		return false, fmt.Errorf("read the running VM: %w", err)
	}
	return vmGone && secretGone && absent(err), nil
}

// vmTrouble are the states KubeVirt shows for a VM that cannot start, in words.
var vmTrouble = map[string]string{
	"ErrorUnschedulable":      "No host has room for the VM",
	"ErrImagePull":            "The VM's image cannot be pulled",
	"ImagePullBackOff":        "The VM's image cannot be pulled",
	"ErrorPvcNotFound":        "The VM's disk is missing",
	"DataVolumeError":         "The VM's disk cannot be made",
	"CrashLoopBackOff":        "The VM stops again and again",
	"Stopped":                 "The VM is stopped",
	"Stopping":                "The VM is stopping",
	"Paused":                  "The VM is paused",
	"Provisioning":            "The VM's disk is being made",
	"WaitingForVolumeBinding": "The VM's disk waits for a volume",
	"Starting":                "The VM is starting",
	"WaitingForReceiver":      "The VM waits for a migration",
	"Terminating":             "The VM is being deleted",
	"Migrating":               "The VM is moving to another host",
}

// vmState reads a VM. vmi is nil while it does not run.
func vmState(vm, vmi *unstructured.Unstructured) State {
	shown := str(vm, "status", "printableStatus")
	if vmi == nil || str(vmi, "status", "phase") != "Running" {
		st := State{Reason: shown, Message: vmTrouble[shown]}
		if st.Reason == "" {
			st.Reason, st.Message = "Creating", "KubeVirt has not looked at the VM yet"
		}
		if st.Message == "" {
			st.Message = "The VM is " + shown
		}
		if why := falseCondition(vm, "Ready"); why != "" {
			st.Message += ": " + why
		}
		// A VM without a volume runs once: its disk is gone when it ends.
		if phase := str(vmi, "status", "phase"); str(vm, "spec", "runStrategy") == runOnce && (phase == "Succeeded" || phase == "Failed") {
			st.Lost, st.Reason = true, "Ended"
			st.Message = "The VM ended, and its disk with it (there is no storage class)"
		}
		return st
	}
	st := State{Provisioned: true, Message: "The VM runs"}
	if host := str(vmi, "status", "nodeName"); host != "" {
		st.Message += " on " + host
	}
	st.Addresses = vmAddresses(vmi)
	if len(st.Addresses) == 0 {
		// Without an address the kubelet's certificate requests cannot be checked: wait for it.
		return State{Reason: "WaitingForAddress", Message: "The VM runs and has no address yet"}
	}
	return st
}

// vmAddresses are those of the interfaces in the VM's spec. The guest agent also reports the ones the hosted
// cluster's pod network makes; they have no name in the spec.
func vmAddresses(vmi *unstructured.Unstructured) []infrav1.MachineAddress {
	var ips []string
	list, _, _ := unstructured.NestedSlice(vmi.Object, "status", "interfaces")
	for _, i := range list {
		nic, ok := i.(map[string]any)
		if !ok || nic["name"] != nicName {
			continue
		}
		all, _, _ := unstructured.NestedStringSlice(nic, "ipAddresses")
		if one, ok := nic["ipAddress"].(string); ok && len(all) == 0 {
			all = []string{one}
		}
		ips = append(ips, all...)
	}
	return addresses(vmi.GetName(), ips)
}

func falseCondition(u *unstructured.Unstructured, kind string) string {
	list, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	for _, i := range list {
		c, ok := i.(map[string]any)
		if ok && c["type"] == kind && c["status"] == "False" {
			msg, _ := c["message"].(string)
			return msg
		}
	}
	return ""
}
