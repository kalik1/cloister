package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

const ignitionPath = "run/cloister/node.ign"

// install asks for the node of this machine and writes it. After a success the machine restarts into it.
func (a *agent) install(ctx context.Context, next protocol.Instruction) {
	var node protocol.Installation
	if err := a.server.post(ctx, protocol.PathInstall, a.bearer(), protocol.InstallRequest{Task: next.Task}, &node); err != nil {
		a.show(ctx, "Cannot install yet: "+err.Error())
		return
	}
	if err := a.writeNode(ctx, node); err != nil {
		a.show(ctx, "The installation failed: "+err.Error())
		_ = a.tell(ctx, protocol.Report{Event: protocol.EventFailed, Task: node.Task, Message: err.Error()})
		return
	}
	if err := a.tell(ctx, protocol.Report{Event: protocol.EventWritten, Task: node.Task, Progress: 100}); errors.Is(err, errRefused) {
		// The pool gave this host back in the meantime. The next report says to erase the disk.
		a.show(ctx, "The node is not wanted any more.")
		return
	}
	a.show(ctx, "The node is installed. Restarting.")
	a.restart(ctx)
}

func (a *agent) writeNode(ctx context.Context, node protocol.Installation) error {
	disk, err := a.hw.target(node.Disk)
	if err != nil {
		return err
	}
	if err := a.release(ctx, disk); err != nil {
		return err
	}
	config := a.hw.path(ignitionPath)
	if err := writePrivate(config, node.Ignition); err != nil {
		return err
	}
	defer os.Remove(config) // it holds the join token
	a.show(ctx, "Installing the node on "+disk+".")

	// --offline: the system to install is on the boot media, so it is the same for every machine and needs no
	// download from the internet.
	args := []string{"install", "/dev/" + disk, "--offline", "--ignition-file", config}
	for _, k := range strings.Fields(a.hw.read("proc/cmdline")) {
		// A machine that is watched over a serial line keeps it.
		if strings.HasPrefix(k, "console=") {
			args = append(args, "--append-karg", k)
		}
	}
	progress := &progressWriter{report: func(percent int32) {
		if _, err := a.report(ctx, protocol.Report{Event: protocol.EventProgress, Task: node.Task, Progress: percent}); err != nil {
			a.log.Warn("could not report the progress", "error", err)
		}
	}}
	if err := a.run.watch(ctx, progress, "coreos-installer", args...); err != nil {
		return fmt.Errorf("%w: %s", err, lastLine(progress.tail))
	}
	if a.hw.uefi() {
		// The firmware finds the disk without it too; with it the node starts even when the stick stays in.
		if err := a.addBootEntry(ctx, disk); err != nil {
			a.log.Warn("could not put the disk first in the firmware's boot order", "error", err)
		}
	}
	return nil
}

func (a *agent) restart(ctx context.Context) {
	if _, err := a.run.run(ctx, "systemctl", "reboot"); err != nil {
		a.show(ctx, "Restart this machine by hand: "+err.Error())
		return
	}
	// Nothing else may happen between here and the restart.
	<-ctx.Done()
}

var percentage = regexp.MustCompile(`\((\d{1,3})%\)`)

// progressWriter reads the percentage coreos-installer prints.
type progressWriter struct {
	report func(int32)
	tail   string
	last   int32
	at     time.Time
}

func (w *progressWriter) Write(p []byte) (int, error) {
	w.tail += string(p)
	if len(w.tail) > 4096 {
		w.tail = w.tail[len(w.tail)-4096:]
	}
	found := percentage.FindAllStringSubmatch(w.tail, -1)
	if len(found) == 0 {
		return len(p), nil
	}
	n, _ := strconv.Atoi(found[len(found)-1][1])
	if percent := int32(n); percent > w.last && time.Since(w.at) > 3*time.Second {
		w.last, w.at = percent, time.Now()
		w.report(percent)
	}
	return len(p), nil
}
