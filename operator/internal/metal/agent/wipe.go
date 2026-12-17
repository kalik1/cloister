package agent

import (
	"context"
	"errors"
	"time"

	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

const (
	wipeAgainAfter = time.Minute
	discardTimeout = 10 * time.Minute
)

// wipe erases the old node from the one disk it was installed on.
func (a *agent) wipe(ctx context.Context, next protocol.Instruction) time.Duration {
	if next.Disk == nil {
		return reportEvery
	}
	if err := a.eraseDisk(ctx, *next.Disk); err != nil {
		a.show(ctx, "The old node could not be erased: "+err.Error())
		_ = a.tell(ctx, protocol.Report{Event: protocol.EventWipeFailed, Task: next.Task, Message: err.Error()})
		return wipeAgainAfter
	}
	inventory := a.hw.inventory()
	a.sent = &inventory
	_ = a.tell(ctx, protocol.Report{Event: protocol.EventWiped, Task: next.Task, Inventory: &inventory})
	return time.Second
}

func (a *agent) eraseDisk(ctx context.Context, want protocol.Disk) error {
	disk, err := a.hw.target(want)
	if err != nil {
		return err
	}
	if err := a.release(ctx, disk); err != nil {
		return err
	}
	a.show(ctx, "Erasing the old node from "+disk+".")

	// The signatures first, partitions before the disk that lists them: nothing on the disk is found again.
	for _, part := range append(a.hw.partitions(disk), disk) {
		if _, err := a.run.run(ctx, "wipefs", "--all", "--force", "/dev/"+part); err != nil {
			return err
		}
	}
	// A solid-state disk can drop everything else at once, the old node's keys too. Others say no, which is fine.
	limited, cancel := context.WithTimeout(ctx, discardTimeout)
	defer cancel()
	if _, err := a.run.run(limited, "blkdiscard", "--force", "/dev/"+disk); err != nil {
		a.log.Info("the disk cannot discard its content; only its signatures are erased", "disk", disk, "reason", err)
	}
	if _, err := a.run.run(ctx, "blockdev", "--rereadpt", "/dev/"+disk); err != nil {
		a.log.Info("the kernel could not read the disk again", "disk", disk, "reason", err)
	}
	_, _ = a.run.run(ctx, "udevadm", "settle", "--timeout=30")
	if len(a.hw.partitions(disk)) > 0 {
		return errors.New("the disk " + disk + " still has partitions")
	}
	if a.hw.uefi() {
		a.removeBootEntries(ctx)
	}
	return nil
}
