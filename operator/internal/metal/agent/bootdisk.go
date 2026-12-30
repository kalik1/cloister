package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

const bootLabel = "Cloister node"

// bootDisk starts the installed node on a machine that came up from the media instead.
func (a *agent) bootDisk(ctx context.Context, next protocol.Instruction) {
	if next.Disk == nil || a.tried == next.Task {
		return
	}
	a.tried = next.Task
	disk, err := a.hw.target(*next.Disk)
	if err == nil {
		if a.hw.uefi() {
			err = a.bootNext(ctx, disk)
		} else {
			err = a.kexec(ctx, disk)
		}
	}
	if err != nil {
		a.log.Error("could not start the node from its disk: remove the boot media and restart the machine", "error", err)
	}
}

type partition struct {
	Path      string `json:"path"`
	Number    int    `json:"partn"`
	Label     string `json:"label"`
	PartLabel string `json:"partlabel"`
	PartType  string `json:"parttype"`
	FSType    string `json:"fstype"`
}

// efiSystem is the type of the partition that UEFI starts from. A node of a hosted cluster also has the label
// EFI-SYSTEM there, and one that k4all's installer wrote has another.
const efiSystem = "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"

// findPartition finds one partition of a disk.
func (a *agent) findPartition(ctx context.Context, disk string, is func(partition) bool) (partition, error) {
	out, err := a.run.run(ctx, "lsblk", "--json", "--list", "--output", "PATH,PARTN,LABEL,PARTLABEL,PARTTYPE,FSTYPE", "/dev/"+disk)
	if err != nil {
		return partition{}, err
	}
	var list struct {
		Devices []partition `json:"blockdevices"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return partition{}, fmt.Errorf("read lsblk's answer: %w", err)
	}
	for _, p := range list.Devices {
		if is(p) {
			return p, nil
		}
	}
	return partition{}, fmt.Errorf("the disk %s does not look like a node", disk)
}

var bootEntry = regexp.MustCompile(`(?m)^Boot([0-9A-Fa-f]{4})\*?\s+` + bootLabel + `(\s|$)`)

// addBootEntry makes the firmware's entry for the node and puts it first.
func (a *agent) addBootEntry(ctx context.Context, disk string) error {
	a.removeBootEntries(ctx)
	esp, err := a.findPartition(ctx, disk, func(p partition) bool {
		return p.PartLabel == "EFI-SYSTEM" || strings.EqualFold(p.PartType, efiSystem)
	})
	if err != nil {
		return err
	}
	loader := map[string]string{"amd64": `\EFI\fedora\shimx64.efi`, "arm64": `\EFI\fedora\shimaa64.efi`}[runtime.GOARCH]
	_, err = a.run.run(ctx, "efibootmgr", "--create", "--disk", "/dev/"+disk, "--part", strconv.Itoa(esp.Number),
		"--label", bootLabel, "--loader", loader)
	return err
}

func (a *agent) removeBootEntries(ctx context.Context) {
	out, err := a.run.run(ctx, "efibootmgr")
	if err != nil {
		return
	}
	for _, m := range bootEntry.FindAllStringSubmatch(out, -1) {
		_, _ = a.run.run(ctx, "efibootmgr", "--bootnum", m[1], "--delete-bootnum")
	}
}

func (a *agent) bootNext(ctx context.Context, disk string) error {
	if err := a.addBootEntry(ctx, disk); err != nil {
		return err
	}
	out, err := a.run.run(ctx, "efibootmgr")
	if err != nil {
		return err
	}
	m := bootEntry.FindStringSubmatch(out)
	if m == nil {
		return errors.New("the firmware did not keep the boot entry")
	}
	if _, err := a.run.run(ctx, "efibootmgr", "--bootnext", m[1]); err != nil {
		return err
	}
	a.restart(ctx)
	return nil
}

// kexec starts the node's kernel from here: a BIOS cannot be told what to start next.
func (a *agent) kexec(ctx context.Context, disk string) error {
	boot, err := a.findPartition(ctx, disk, func(p partition) bool { return p.Label == "boot" })
	if err != nil {
		// k4all's installer gives /boot no label. It is the first partition with a file system for Linux.
		boot, err = a.findPartition(ctx, disk, func(p partition) bool { return p.FSType == "xfs" || p.FSType == "ext4" })
	}
	if err != nil {
		return err
	}
	dir := a.hw.path("run/cloister/boot")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if _, err := a.run.run(ctx, "mount", "-o", "ro", boot.Path, dir); err != nil {
		return err
	}
	e, err := readBootEntry(dir)
	if err == nil {
		_, err = a.run.run(ctx, "kexec", "--load", filepath.Join(dir, e.kernel),
			"--initrd="+filepath.Join(dir, e.initrd), "--command-line="+e.options)
	}
	if _, unmount := a.run.run(ctx, "umount", dir); err == nil {
		err = unmount
	}
	if err != nil {
		return err
	}
	if _, err := a.run.run(ctx, "systemctl", "kexec"); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

type loaderEntry struct{ kernel, initrd, options string }

// readBootEntry reads what GRUB would start: the newest entry of the boot loader specification, with Fedora
// CoreOS' mark for a first start.
func readBootEntry(dir string) (loaderEntry, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "loader/entries/*.conf"))
	var best loaderEntry
	newest := -1
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return loaderEntry{}, err
		}
		e, version := loaderEntry{}, 0
		for _, line := range strings.Split(string(b), "\n") {
			key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
			switch value = strings.TrimSpace(value); key {
			case "version":
				version, _ = strconv.Atoi(value)
			case "linux":
				e.kernel = value
			case "initrd":
				e.initrd = value
			case "options":
				e.options = value
			}
		}
		if version > newest && e.kernel != "" && e.initrd != "" {
			newest, best = version, e
		}
	}
	if newest < 0 {
		return loaderEntry{}, errors.New("the node's boot partition has no boot entry")
	}
	first := ""
	if _, err := os.Stat(filepath.Join(dir, "ignition.firstboot")); err == nil {
		first = "ignition.firstboot"
	}
	best.options = strings.TrimSpace(strings.ReplaceAll(best.options, "$ignition_firstboot", first))
	return best, nil
}
