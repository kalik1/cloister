package agent

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// hardware reads the machine from /sys and /proc under root.
type hardware struct {
	root string
	// local is the address this machine reaches the boot server from; nil func or nil address when nobody knows.
	local func() net.IP
}

func (h hardware) path(parts ...string) string {
	return filepath.Join(append([]string{h.root}, parts...)...)
}

func (h hardware) read(parts ...string) string {
	b, err := os.ReadFile(h.path(parts...))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (h hardware) number(parts ...string) int64 {
	n, _ := strconv.ParseInt(h.read(parts...), 10, 64)
	return n
}

func (h hardware) list(parts ...string) []string {
	entries, _ := os.ReadDir(h.path(parts...))
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func (h hardware) inventory() v1alpha1.HostInventory {
	model, count, virtual := h.cpu()
	i := v1alpha1.HostInventory{
		Manufacturer: h.read("sys/class/dmi/id/sys_vendor"),
		Product:      h.read("sys/class/dmi/id/product_name"),
		SerialNumber: h.read("sys/class/dmi/id/product_serial"),
		SystemUUID:   h.read("sys/class/dmi/id/product_uuid"),
		Architecture: runtime.GOARCH,
		CPUModel:     model,
		CPUs:         count,
		Memory:       *resource.NewQuantity(h.memory(), resource.BinarySI),
		Firmware:     "BIOS",
		Virtual:      virtual,
		Disks:        h.disks(),
		NICs:         h.nics(),
		GPUs:         h.gpus(),
	}
	if h.uefi() {
		i.Firmware = "UEFI"
	}
	return i
}

func (h hardware) uefi() bool {
	_, err := os.Stat(h.path("sys/firmware/efi"))
	return err == nil
}

func (h hardware) cpu() (model string, count int32, virtual bool) {
	f, err := os.Open(h.path("proc/cpuinfo"))
	if err != nil {
		return "", 0, false
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		key, value, _ := strings.Cut(lines.Text(), ":")
		switch strings.TrimSpace(key) {
		case "processor":
			count++
		case "model name":
			model = strings.TrimSpace(value)
		case "flags":
			virtual = virtual || slices.Contains(strings.Fields(value), "hypervisor")
		}
	}
	return model, count, virtual
}

// memory is what is installed, not what the kernel left over: a pool that asks for 64Gi means a machine sold with
// 64 GiB.
func (h hardware) memory() int64 {
	const blocks = "sys/devices/system/memory"
	size, err := strconv.ParseInt(h.read(blocks, "block_size_bytes"), 16, 64)
	var total int64
	if err == nil {
		for _, b := range h.list(blocks) {
			if strings.HasPrefix(b, "memory") && h.read(blocks, b, "online") == "1" {
				total += size
			}
		}
	}
	if total > 0 {
		return total
	}
	for _, line := range strings.Split(h.read("proc/meminfo"), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "MemTotal:" {
			kib, _ := strconv.ParseInt(f[1], 10, 64)
			return kib * 1024
		}
	}
	return 0
}

func (h hardware) nics() []v1alpha1.HostNIC {
	var out []v1alpha1.HostNIC
	var local net.IP
	if h.local != nil {
		local = h.local()
	}
	for _, name := range h.list("sys/class/net") {
		// Only cards have a device: bridges, loopback and tunnels do not.
		if _, err := os.Stat(h.path("sys/class/net", name, "device")); err != nil {
			continue
		}
		mac := h.read("sys/class/net", name, "address")
		if _, err := net.ParseMAC(mac); err != nil {
			continue
		}
		n := v1alpha1.HostNIC{Name: name, MAC: mac, LinkUp: h.read("sys/class/net", name, "carrier") == "1"}
		if speed := h.number("sys/class/net", name, "speed"); speed > 0 {
			n.SpeedMbps = int32(speed)
		}
		if i, err := net.InterfaceByName(name); err == nil && i.HardwareAddr.String() == mac {
			addresses, _ := i.Addrs()
			// The node's fixed address goes to this card when nobody names another one.
			n.Uplink = holds(addresses, local)
			for _, a := range addresses {
				if ip, ok := a.(*net.IPNet); ok && ip.IP.IsGlobalUnicast() {
					n.Addresses = append(n.Addresses, ip.IP.String())
				}
			}
		}
		out = append(out, n)
	}
	return out
}

// holds tells whether one of a card's addresses is the given one.
func holds(addresses []net.Addr, local net.IP) bool {
	return local != nil && slices.ContainsFunc(addresses, func(a net.Addr) bool {
		ip, ok := a.(*net.IPNet)
		return ok && ip.IP.Equal(local)
	})
}

// plainDisplays are makers of chips that only show a screen: those of baseboard controllers and of virtual machines.
// Nearly every server has one. Counted as a graphics card, it would hide which servers have a real one.
var plainDisplays = map[string]bool{
	"1a03": true, // ASPEED
	"102b": true, // Matrox
	"1013": true, // Cirrus Logic
	"1234": true, // QEMU
	"1b36": true, // QXL
	"1af4": true, // virtio
	"15ad": true, // VMware
	"1414": true, // Hyper-V
}

func (h hardware) gpus() []string {
	const devices = "sys/bus/pci/devices"
	var out []string
	for _, d := range h.list(devices) {
		// Display controllers: VGA (0300), 3D (0302), other (0380).
		if !strings.HasPrefix(h.read(devices, d, "class"), "0x03") {
			continue
		}
		vendor := strings.TrimPrefix(h.read(devices, d, "vendor"), "0x")
		// Intel's graphics inside the processor are always at this address; its cards are not.
		inProcessor := vendor == "8086" && strings.HasSuffix(d, ":00:02.0")
		if plainDisplays[vendor] || inProcessor {
			continue
		}
		out = append(out, h.pciName(vendor, strings.TrimPrefix(h.read(devices, d, "device"), "0x")))
	}
	return out
}

// pciName looks a device up in the list Fedora CoreOS brings.
func (h hardware) pciName(vendor, device string) string {
	f, err := os.Open(h.path("usr/share/hwdata/pci.ids"))
	if err != nil {
		return "PCI " + vendor + ":" + device
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	maker := ""
	for lines.Scan() {
		line := lines.Text()
		if maker == "" {
			maker, _ = strings.CutPrefix(line, vendor+"  ")
			if maker == line {
				maker = ""
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "\t") {
			break // the next maker: this device is not in the list
		}
		if name, ok := strings.CutPrefix(line, "\t"+device+"  "); ok {
			return maker + " " + name
		}
	}
	if maker == "" {
		maker = "PCI " + vendor
	}
	return maker + " " + device
}
