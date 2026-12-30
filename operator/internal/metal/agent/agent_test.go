package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

// fakeRunner writes down what would have run. answers are the outputs by program; fail the programs that fail.
type fakeRunner struct {
	ran     []string
	answers map[string]string
	fail    map[string]bool
	onRun   func(command string)
}

func (r *fakeRunner) run(_ context.Context, name string, args ...string) (string, error) {
	command := strings.Join(append([]string{name}, args...), " ")
	r.ran = append(r.ran, command)
	if r.onRun != nil {
		r.onRun(command)
	}
	if r.fail[name] {
		return "", errors.New(name + " failed")
	}
	return r.answers[name], nil
}

func (r *fakeRunner) watch(ctx context.Context, out io.Writer, name string, args ...string) error {
	_, _ = io.WriteString(out, "Read disk 1.2 GiB/2.4 GiB (50%)\r")
	_, err := r.run(ctx, name, args...)
	return err
}

// touched are the devices a command that writes was pointed at.
func (r *fakeRunner) touched() []string {
	var out []string
	for _, c := range r.ran {
		f := strings.Fields(c)
		if !slices.Contains([]string{"wipefs", "blkdiscard", "coreos-installer", "dmsetup", "mdadm"}, f[0]) {
			continue
		}
		for _, w := range f[1:] {
			if strings.HasPrefix(w, "/dev/") && !strings.HasPrefix(w, "/dev/shm/") && !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	slices.Sort(out)
	return out
}

// testMachine has a data disk with LVM (sda), an NVMe with an old node, a USB SSD that says it is a fixed disk, and
// a disk the live system runs from.
func testMachine(t *testing.T) hardware {
	t.Helper()
	h := hardware{root: t.TempDir()}
	write := func(path, content string) {
		t.Helper()
		p := h.path(path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, path string) {
		t.Helper()
		p := h.path(path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	disk := func(name, bus, sectors, content string, partitions ...string) {
		at := "sys/devices/" + bus + "/block/" + name
		write(at+"/size", sectors)
		write(at+"/removable", "0")
		write(at+"/ro", "0")
		write(at+"/queue/rotational", "0")
		link("../devices/"+bus+"/block/"+name, "sys/block/"+name)
		link("../../devices/"+bus+"/block/"+name, "sys/class/block/"+name)
		write("dev/"+name, content)
		for _, p := range partitions {
			write(at+"/"+p+"/partition", "1")
			link("../../devices/"+bus+"/block/"+name+"/"+p, "sys/class/block/"+p)
		}
	}
	disk("sda", "pci0/ata1", "976773168", "LVM2", "sda1")
	disk("nvme0n1", "pci0/nvme", "976773168", "EFI PART", "nvme0n1p3", "nvme0n1p4")
	disk("sdb", "pci0/usb1/1-1", "500118192", "\x00\x00")
	disk("sdc", "pci0/ata2", "500118192", "iso", "sdc1")
	disk("sr0", "pci0/ata3", "2097152", "")
	disk("loop0", "virtual", "2097152", "")
	link("../../sda", "dev/disk/by-id/ata-DATA")
	link("../../sda1", "dev/disk/by-id/ata-DATA-part1")
	link("../../nvme0n1", "dev/disk/by-id/nvme-eui.0011")
	link("../../nvme0n1", "dev/disk/by-id/nvme-FAST_123")
	link("../../sdb", "dev/disk/by-path/pci-0000:00:1-usb-0")
	if err := os.MkdirAll(h.path("sys/class/block/nvme0n1p4/holders/dm-0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(h.path("sys/class/block/sda1/holders/dm-7"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("proc/self/mounts", "tmpfs / tmpfs rw 0 0\n/dev/sdc1 /run/media/iso iso9660 ro 0 0\n")
	write("proc/cpuinfo", "processor\t: 0\nmodel name\t: Fast CPU\nflags\t\t: fpu hypervisor\n\nprocessor\t: 1\nmodel name\t: Fast CPU\n")
	write("proc/meminfo", "MemTotal:       16000000 kB\n")
	write("proc/cmdline", "rw console=tty0 console=ttyS0,115200 quiet\n")
	write("sys/bus/pci/devices/0000:01:00.0/class", "0x030200")
	write("sys/bus/pci/devices/0000:01:00.0/vendor", "0x10de")
	write("sys/bus/pci/devices/0000:01:00.0/device", "0x2204")
	for address, vendor := range map[string]string{"0000:00:02.0": "0x8086", "0000:02:00.0": "0x1a03", "0000:03:00.0": "0x1234"} {
		write("sys/bus/pci/devices/"+address+"/class", "0x030000")
		write("sys/bus/pci/devices/"+address+"/vendor", vendor)
		write("sys/bus/pci/devices/"+address+"/device", "0x1111")
	}
	write("usr/share/hwdata/pci.ids", "1002  AMD\n\t2204  Wrong one\n10de  NVIDIA\n\t2203  Other\n\t2204  GA102 [GeForce RTX 3090]\n10df  Next\n")
	return h
}

func testAgent(t *testing.T, h hardware, r *fakeRunner) *agent {
	return &agent{
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), hw: h, run: r,
		screen: screen{path: filepath.Join(t.TempDir(), "issue")},
	}
}

func TestInventory(t *testing.T) {
	i := testMachine(t).inventory()
	var names []string
	for _, d := range i.Disks {
		names = append(names, d.Name)
	}
	if strings.Join(names, " ") != "nvme0n1 sda sdb" {
		t.Errorf("disks %v: the live system's disk, CDs and loops must not be there", names)
	}
	nvme, usb := i.Disks[0], i.Disks[2]
	if nvme.ByID != "/dev/disk/by-id/nvme-FAST_123" || !nvme.HasData || nvme.Kind != "NVMe" || nvme.Size.Value() != 500107862016 {
		t.Errorf("NVMe: %+v", nvme)
	}
	// People copy any name of a disk from /dev/disk/by-id: the others are reported too, never a partition's.
	if !slices.Equal(nvme.Aliases, []string{"/dev/disk/by-id/nvme-eui.0011"}) || len(i.Disks[1].Aliases) != 0 {
		t.Errorf("other names: %v and %v", nvme.Aliases, i.Disks[1].Aliases)
	}
	if !usb.Removable || usb.HasData || usb.ByID != "/dev/disk/by-path/pci-0000:00:1-usb-0" {
		t.Errorf("USB disk: %+v", usb)
	}
	if i.CPUs != 2 || i.CPUModel != "Fast CPU" || !i.Virtual || i.Firmware != "BIOS" || i.Memory.Value() != 16000000*1024 {
		t.Errorf("%+v", i)
	}
	if len(i.GPUs) != 1 || i.GPUs[0] != "NVIDIA GA102 [GeForce RTX 3090]" {
		t.Errorf("GPUs %v", i.GPUs)
	}
}

func TestTarget(t *testing.T) {
	h := testMachine(t)
	const size = 500107862016
	for name, c := range map[string]struct {
		want protocol.Disk
		disk string
		err  string
	}{
		"by ID, with a name from another start": {protocol.Disk{Name: "sda", ByID: "/dev/disk/by-id/nvme-FAST_123", Bytes: size}, "nvme0n1", ""},
		"by name":                               {protocol.Disk{Name: "sda", Bytes: size}, "sda", ""},
		"gone: never the one with its name":     {protocol.Disk{Name: "sda", ByID: "/dev/disk/by-id/ata-OLD", Bytes: size}, "", "not in this machine"},
		"another size":                          {protocol.Disk{Name: "sda", Bytes: size + 512}, "", "stays untouched"},
		"the live system's disk":                {protocol.Disk{Name: "sdc", Bytes: 256060514304}, "", "not in this machine"},
		"a partition":                           {protocol.Disk{Name: "sda1", Bytes: size}, "", "not in this machine"},
		"nothing":                               {protocol.Disk{}, "", "not in this machine"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := h.target(c.want)
			if got != c.disk || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}
}

func TestEraseTouchesOneDisk(t *testing.T) {
	h := testMachine(t)
	r := &fakeRunner{}
	r.onRun = func(c string) {
		if c == "wipefs --all --force /dev/nvme0n1" { // the partitions go with the table
			for _, p := range []string{"nvme0n1p3", "nvme0n1p4"} {
				if err := os.RemoveAll(h.path("sys/devices/pci0/nvme/block/nvme0n1", p)); err != nil {
					t.Error(err)
				}
			}
		}
	}
	a := testAgent(t, h, r)
	if err := a.eraseDisk(t.Context(), protocol.Disk{Name: "nvme0n1", ByID: "/dev/disk/by-id/nvme-FAST_123", Bytes: 500107862016}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.touched(), " "); got != "/dev/dm-0 /dev/nvme0n1 /dev/nvme0n1p3 /dev/nvme0n1p4" {
		t.Errorf("touched %s", got)
	}

	wrong := &fakeRunner{}
	if err := testAgent(t, testMachine(t), wrong).eraseDisk(t.Context(), protocol.Disk{Name: "sda", Bytes: 1}); err == nil || len(wrong.ran) != 0 {
		t.Errorf("a disk of another size: error %v, ran %v", err, wrong.ran)
	}
}

func TestEraseReportsAFailure(t *testing.T) {
	h := testMachine(t)
	want := protocol.Disk{Name: "nvme0n1", Bytes: 500107862016}
	if err := testAgent(t, h, &fakeRunner{fail: map[string]bool{"wipefs": true}}).eraseDisk(t.Context(), want); err == nil {
		t.Error("a wipe that failed was reported as done")
	}
	if err := testAgent(t, h, &fakeRunner{}).eraseDisk(t.Context(), want); err == nil || !strings.Contains(err.Error(), "still has partitions") {
		t.Errorf("partitions are left: %v", err)
	}
}

func TestWriteNode(t *testing.T) {
	h := testMachine(t)
	r := &fakeRunner{}
	secret := false
	r.onRun = func(c string) {
		if !strings.HasPrefix(c, "coreos-installer") {
			return
		}
		st, err := os.Stat(h.path(ignitionPath))
		secret = err == nil && st.Mode().Perm() == 0o600
	}
	a := testAgent(t, h, r)
	a.server = &serverClient{url: "https://127.0.0.1:1", http: nil}
	a.server.http = newOfflineClient()
	node := protocol.Installation{Task: "t", Disk: protocol.Disk{Name: "nvme0n1", Bytes: 500107862016}, Ignition: []byte(`{}`)}
	if err := a.writeNode(t.Context(), node); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.touched(), " "); got != "/dev/dm-0 /dev/nvme0n1" {
		t.Errorf("touched %s", got)
	}
	last := r.ran[len(r.ran)-1]
	if !strings.Contains(last, "--offline") || !strings.Contains(last, "--append-karg console=ttyS0,115200") || strings.Contains(last, "quiet") {
		t.Errorf("ran %s", last)
	}
	if !secret {
		t.Error("the Ignition config was readable by others, or missing")
	}
	if _, err := os.Stat(h.path(ignitionPath)); !os.IsNotExist(err) {
		t.Error("the join token stays in the live system")
	}

	node.Disk.Bytes++
	r.ran = nil
	if err := a.writeNode(t.Context(), node); err == nil || len(r.ran) != 0 {
		t.Errorf("a disk of another size: error %v, ran %v", err, r.ran)
	}
}

func TestBootEntries(t *testing.T) {
	h := testMachine(t)
	if err := os.MkdirAll(h.path("sys/firmware/efi"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{answers: map[string]string{
		"lsblk":      `{"blockdevices":[{"path":"/dev/nvme0n1","partn":null,"label":null,"partlabel":null},{"path":"/dev/nvme0n1p2","partn":2,"label":"EFI-SYSTEM","partlabel":"EFI-SYSTEM"}]}`,
		"efibootmgr": "BootOrder: 0001,0007\nBoot0001* Windows Boot Manager\tHD(1)\nBoot0007* Cloister node\tHD(2)\n",
	}}
	a := testAgent(t, h, r)
	if err := a.addBootEntry(t.Context(), "nvme0n1"); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(r.ran, "\n")
	if strings.Contains(all, "--bootnum 0001") || !strings.Contains(all, "--bootnum 0007 --delete-bootnum") || !strings.Contains(all, "--disk /dev/nvme0n1 --part 2") {
		t.Errorf("ran\n%s", all)
	}
}

// The partitions of a node that k4all's installer wrote (k4all v2.8.0): other labels than those of Fedora CoreOS.
func TestStartsANodeOfK4allFromItsDisk(t *testing.T) {
	const efi = `{"path":"/dev/sda","partn":null,"label":null,"partlabel":null,"parttype":null,"fstype":null},
{"path":"/dev/sda1","partn":1,"label":null,"partlabel":"EFI System Partition","parttype":"c12a7328-f81f-11d2-ba4b-00a0c93ec93b","fstype":"vfat"},`
	const bios = `{"path":"/dev/sda1","partn":1,"label":null,"partlabel":null,"parttype":"21686148-6449-6e6f-744e-656564454649","fstype":null},`
	const rest = `{"path":"/dev/sda2","partn":2,"label":null,"partlabel":null,"parttype":"0fc63daf-8483-4772-8e79-3d69d8477de4","fstype":"xfs"},
{"path":"/dev/sda3","partn":3,"label":null,"partlabel":null,"parttype":"e6d6d379-f507-44c2-a23c-238f2a3df928","fstype":"LVM2_member"},
{"path":"/dev/mapper/rootvg-rootlv","partn":null,"label":null,"partlabel":null,"parttype":null,"fstype":"xfs"}`

	r := &fakeRunner{answers: map[string]string{"lsblk": `{"blockdevices":[` + efi + rest + `]}`}}
	a := testAgent(t, testMachine(t), r)
	if err := a.addBootEntry(t.Context(), "sda"); err != nil || !strings.Contains(strings.Join(r.ran, "\n"), "--disk /dev/sda --part 1 ") {
		t.Errorf("UEFI: %v, ran %q", err, r.ran)
	}

	h := testMachine(t)
	entry := h.path("run/cloister/boot/loader/entries/ostree-1.conf")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("version 1\noptions root=UUID=1\nlinux /boot/ostree/x/vmlinuz\ninitrd /boot/ostree/x/initramfs.img\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = &fakeRunner{answers: map[string]string{"lsblk": `{"blockdevices":[` + bios + rest + `]}`}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the live system ends
	err := testAgent(t, h, r).kexec(ctx, "sda")
	ran := strings.Join(r.ran, "\n")
	if err != nil || !strings.Contains(ran, "mount -o ro /dev/sda2 ") || !strings.Contains(ran, "/boot/ostree/x/vmlinuz") || !strings.Contains(ran, "systemctl kexec") {
		t.Errorf("BIOS: %v, ran %q", err, r.ran)
	}
}

func TestReadBootEntry(t *testing.T) {
	dir := t.TempDir()
	for path, text := range map[string]string{
		"loader/entries/ostree-1.conf": "title Fedora CoreOS (ostree:1)\nversion 1\noptions old\nlinux /ostree/old/vmlinuz\ninitrd /ostree/old/initrd\n",
		"loader/entries/ostree-2.conf": "title Fedora CoreOS (ostree:0)\nversion 2\noptions rw $ignition_firstboot ostree=/x root=UUID=1\nlinux /ostree/new/vmlinuz\ninitrd /ostree/new/initrd\n",
		"ignition.firstboot":           "",
	} {
		p := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e, err := readBootEntry(dir)
	if err != nil || e.kernel != "/ostree/new/vmlinuz" || e.options != "rw ignition.firstboot ostree=/x root=UUID=1" {
		t.Errorf("%+v, %v", e, err)
	}
	if err := os.Remove(filepath.Join(dir, "ignition.firstboot")); err != nil {
		t.Fatal(err)
	}
	if e, _ := readBootEntry(dir); strings.Contains(e.options, "ignition") {
		t.Errorf("a node that ran before must not run Ignition again: %s", e.options)
	}
	if _, err := readBootEntry(t.TempDir()); err == nil {
		t.Error("an empty boot partition is an error")
	}
}
