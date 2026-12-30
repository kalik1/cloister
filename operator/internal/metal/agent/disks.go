package agent

import (
	"cmp"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// notDisks are block devices that are no disk of the machine.
var notDisks = []string{"loop", "ram", "zram", "sr", "dm-", "md", "fd", "nbd", "mtdblock"}

// Every file system and partition table leaves something in the first 128 KiB.
const probeSize = 128 << 10

func (h hardware) disks() []v1alpha1.HostDisk {
	ids, aliases := h.diskIDs()
	live := h.liveDisk()
	var out []v1alpha1.HostDisk
	for _, name := range h.list("sys/block") {
		if name == live || slices.ContainsFunc(notDisks, func(p string) bool { return strings.HasPrefix(name, p) }) {
			continue
		}
		// eMMC boot and replay areas are not for data.
		if strings.HasPrefix(name, "mmcblk") && (strings.Contains(name, "boot") || strings.Contains(name, "rpmb")) {
			continue
		}
		size := h.number("sys/block", name, "size") * 512 // sysfs counts in 512 bytes whatever the disk's sectors
		if size <= 0 || h.read("sys/block", name, "ro") == "1" {
			continue
		}
		device, _ := filepath.EvalSymlinks(h.path("sys/block", name))
		out = append(out, v1alpha1.HostDisk{
			Name: name, ByID: ids[name], Aliases: aliases[name], Size: *resource.NewQuantity(size, resource.DecimalSI),
			Model:  h.diskModel(name),
			Serial: h.diskSerial(name),
			Kind:   h.diskKind(name),
			// A stick that calls itself a fixed disk is still on USB.
			Removable: h.read("sys/block", name, "removable") == "1" || strings.Contains(device, "/usb"),
			HasData:   len(h.partitions(name)) > 0 || h.written(name),
		})
	}
	return out
}

func (h hardware) diskModel(name string) string {
	vendor := h.read("sys/block", name, "device/vendor")
	if strings.HasPrefix(vendor, "0x") {
		vendor = "" // a number, not a name: virtio and NVMe
	}
	return strings.TrimSpace(vendor + " " + h.read("sys/block", name, "device/model"))
}

// diskSerial is what udev found, or the kernel itself. Many disks of virtual machines have none.
func (h hardware) diskSerial(name string) string {
	found := map[string]string{}
	for _, line := range strings.Split(h.read("run/udev/data", "b"+h.read("sys/block", name, "dev")), "\n") {
		if key, value, ok := strings.Cut(strings.TrimPrefix(line, "E:"), "="); ok {
			found[key] = strings.TrimSpace(value)
		}
	}
	return cmp.Or(found["ID_SCSI_SERIAL"], found["ID_SERIAL_SHORT"], h.read("sys/block", name, "serial"), h.read("sys/block", name, "device/serial"))
}

func (h hardware) diskKind(name string) string {
	vendor := h.read("sys/block", name, "device/vendor")
	switch {
	case strings.HasPrefix(name, "vd"), strings.HasPrefix(name, "xvd"), vendor == "QEMU", vendor == "VMware", vendor == "Msft":
		return "Virtual"
	case strings.HasPrefix(name, "nvme"):
		return "NVMe"
	case h.read("sys/block", name, "queue/rotational") == "1":
		return "HDD"
	}
	return "SSD"
}

func (h hardware) partitions(disk string) []string {
	var out []string
	for _, e := range h.list("sys/block", disk) {
		if strings.HasPrefix(e, disk) {
			out = append(out, e)
		}
	}
	return out
}

// written tells whether the disk's beginning holds anything but zeros. A disk that cannot be read counts as
// written: the person who approves must look.
func (h hardware) written(disk string) bool {
	f, err := os.Open(h.path("dev", disk))
	if err != nil {
		return true
	}
	defer f.Close()
	b := make([]byte, probeSize)
	n, err := io.ReadFull(f, b)
	if n == 0 && err != nil {
		return true
	}
	return slices.ContainsFunc(b[:n], func(c byte) bool { return c != 0 })
}

// maxAliases is more than any disk has; a machine with thousands of paths to one disk must not fill its Host.
const maxAliases = 16

// diskIDs finds a name for each disk that stays the same when the machine counts its disks in another order, and
// the other such names the disk has: people copy any of them from /dev/disk/by-id.
func (h hardware) diskIDs() (best map[string]string, aliases map[string][]string) {
	// Names with the model and the serial number first: people know them from the label.
	order := []string{"nvme-", "ata-", "scsi-", "virtio-", "mmc-", "usb-", "wwn-"}
	ranks, out, all := map[string]int{}, map[string]string{}, map[string][]string{}
	take := func(dir, id string, rank int) {
		if strings.Contains(id, "-part") {
			return
		}
		target, err := os.Readlink(h.path(dir, id))
		if err != nil {
			return
		}
		name, link := filepath.Base(target), "/"+dir+"/"+id
		all[name] = append(all[name], link)
		if old, ok := ranks[name]; !ok || rank < old {
			ranks[name], out[name] = rank, link
		}
	}
	for _, id := range h.list("dev/disk/by-id") {
		rank := slices.IndexFunc(order, func(p string) bool { return strings.HasPrefix(id, p) })
		if rank < 0 || strings.HasPrefix(id, "nvme-eui.") || strings.HasPrefix(id, "nvme-nvme.") {
			rank = len(order)
		}
		take("dev/disk/by-id", id, rank)
	}
	for _, id := range h.list("dev/disk/by-path") {
		take("dev/disk/by-path", id, len(order)+1)
	}
	for name, links := range all {
		links = slices.DeleteFunc(links, func(l string) bool { return l == out[name] })
		all[name] = links[:min(len(links), maxAliases)]
	}
	return out, all
}

// liveDisk is the disk the live system was started from, empty for a start over the network.
func (h hardware) liveDisk() string {
	for _, line := range strings.Split(h.read("proc/self/mounts"), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[1] != "/run/media/iso" {
			continue
		}
		device, err := filepath.EvalSymlinks(h.path(f[0]))
		if err != nil {
			device = f[0]
		}
		return h.diskOf(filepath.Base(device))
	}
	return ""
}

// diskOf is the disk a partition is on.
func (h hardware) diskOf(name string) string {
	real, err := filepath.EvalSymlinks(h.path("sys/class/block", name))
	if err != nil {
		return name
	}
	if _, err := os.Stat(filepath.Join(real, "partition")); err == nil {
		return filepath.Base(filepath.Dir(real))
	}
	return name
}
