package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

// target finds the disk the server means and refuses anything else. Disk names change between two starts: the ID
// decides, and the size must fit too. The disk of the live system is never in the list.
func (h hardware) target(want protocol.Disk) (string, error) {
	for _, d := range h.disks() {
		if want.ByID != "" && d.ByID != want.ByID || want.ByID == "" && d.Name != want.Name {
			continue
		}
		if d.Size.Value() != want.Bytes {
			return "", fmt.Errorf("the disk %s has %d bytes and not %d: it is not the disk that was chosen, so it stays untouched", d.Name, d.Size.Value(), want.Bytes)
		}
		return d.Name, nil
	}
	name := want.ByID
	if name == "" {
		name = want.Name
	}
	return "", fmt.Errorf("the disk %s is not in this machine any more", name)
}

// release stops what the live system built on a disk (LVM volumes, software RAID), which would keep it busy. That
// only takes the volumes out of use: the other disks of a volume group keep their data.
func (a *agent) release(ctx context.Context, disk string) error {
	for _, part := range append([]string{disk}, a.hw.partitions(disk)...) {
		if err := a.stopHolders(ctx, part, 0); err != nil {
			return err
		}
	}
	return nil
}

func (a *agent) stopHolders(ctx context.Context, device string, depth int) error {
	if depth > 8 {
		return fmt.Errorf("the volumes on %s are stacked too deep", device)
	}
	for _, holder := range a.hw.list("sys/class/block", device, "holders") {
		if err := a.stopHolders(ctx, holder, depth+1); err != nil {
			return err
		}
		var err error
		switch {
		case strings.HasPrefix(holder, "dm-"):
			_, err = a.run.run(ctx, "dmsetup", "remove", "--retry", "/dev/"+holder)
		case strings.HasPrefix(holder, "md"):
			_, err = a.run.run(ctx, "mdadm", "--stop", "/dev/"+holder)
		default:
			err = fmt.Errorf("%s is in use by %s", device, holder)
		}
		if err != nil {
			return fmt.Errorf("take %s out of use: %w", holder, err)
		}
	}
	return nil
}
