package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kalik1/cloister/operator/internal/metal/isoeditor"
	"github.com/kalik1/cloister/operator/internal/metal/nodeapproval"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

const (
	// installerDir is in memory, as everything of the live system.
	installerDir = "run/cloister/installer"
	// trustPath are the CAs that programs trust, in the live system and in the installer's initrd alike.
	trustPath = "etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem"
)

// startInstaller puts the installer of k4all in the place of the live system. No disk is touched here: the installer
// does that, after it has asked the boot server once more.
func (a *agent) startInstaller(ctx context.Context, next protocol.Instruction) {
	var plan protocol.Installer
	if err := a.server.post(ctx, protocol.PathInstaller, a.bearer(), protocol.InstallRequest{Task: next.Task}, &plan); err != nil {
		a.show(ctx, "Cannot install yet: "+err.Error())
		return
	}
	err := a.loadInstaller(ctx, plan)
	if errors.Is(err, errLater) {
		a.show(ctx, "Cannot install yet: "+err.Error())
		return
	}
	if err == nil {
		err = a.goInstaller(ctx, plan)
	}
	if ctx.Err() != nil {
		return // the live system ends, as it should
	}
	// Still here: the installer did not start.
	_, _ = a.run.run(ctx, "kexec", "-u")
	a.show(ctx, "The installation failed. Nothing was erased: "+err.Error())
	_ = a.tell(ctx, protocol.Report{Event: protocol.EventFailed, Task: plan.Task, Message: err.Error()})
}

// errLater is a problem before the kickstart was given: the machine tries again under the same approval.
var errLater = errors.New("not now")

// loadInstaller checks the machine, fetches the installer and loads it with its kickstart. The kickstart comes last:
// it is given only once.
func (a *agent) loadInstaller(ctx context.Context, plan protocol.Installer) error {
	if err := a.fits(plan); err != nil {
		return err
	}
	dir := a.hw.path(installerDir)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// The kickstart holds the join data: it is gone from here before the next question, whatever happens.
	defer os.RemoveAll(dir)
	kernel, initrd := filepath.Join(dir, "vmlinuz"), filepath.Join(dir, "initrd.img")
	for path, file := range map[string]protocol.InstallerFile{kernel: plan.Kernel, initrd: plan.Initrd} {
		name := filepath.Base(path)
		a.show(ctx, "Fetching the installer of k4all: "+name+".")
		err := a.server.fetch(ctx, file, path, func(percent int32) {
			if _, err := a.report(ctx, protocol.Report{Event: protocol.EventProgress, Task: plan.Task, Progress: percent}); err != nil {
				a.log.Warn("could not report", "error", err)
			}
		})
		if errors.Is(err, errDamaged) {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err != nil {
			return fmt.Errorf("%w: fetch %s: %w", errLater, name, err)
		}
	}

	var data protocol.InstallerData
	if err := a.server.post(ctx, protocol.PathInstallerData, a.bearer(), protocol.InstallRequest{Task: plan.Task}, &data); err != nil {
		if errors.Is(err, errRefused) {
			return fmt.Errorf("%w: %w", errLater, err) // nothing was given; the next report says what to do
		}
		return fmt.Errorf("ask for the join data: %w", err)
	}
	if err := a.addToInitrd(initrd, data.Kickstart); err != nil {
		return fmt.Errorf("prepare the installer: %w", err)
	}
	arguments := append([]string{}, plan.Arguments...)
	for _, k := range strings.Fields(a.hw.read("proc/cmdline")) {
		// A machine that is watched over a serial line keeps it.
		if strings.HasPrefix(k, "console=") {
			arguments = append(arguments, k)
		}
	}
	// -s: the kernel itself checks the signature of the next one, which Secure Boot asks for.
	if _, err := a.run.run(ctx, "kexec", "-s", "-l", kernel, "--initrd="+initrd, "--command-line="+strings.Join(arguments, " ")); err != nil {
		return fmt.Errorf("load the installer: %w", err)
	}
	return nil
}

// fits checks what the approval says about this machine, on the machine as it is now.
func (a *agent) fits(plan protocol.Installer) error {
	if have := a.hw.memory(); have < plan.MinMemory {
		return fmt.Errorf("the machine has %d MiB of memory, and the installer of k4all needs 4 GiB", have>>20)
	}
	_, err := nodeapproval.FindDisk(a.hw.disks(), plan.Disk)
	return err
}

// addToInitrd puts the kickstart and Cloister's CA behind the installer's initrd. The CA joins the public ones: the
// installer fetches its own files from the boot server, and the image of k4all from a public registry.
func (a *agent) addToInitrd(initrd string, kickstart []byte) error {
	trusted, err := os.ReadFile(a.hw.path(trustPath))
	if err != nil {
		return err
	}
	trusted = append(append(trusted, '\n'), a.server.ca...)
	more, err := isoeditor.Archive(
		isoeditor.ArchiveFile{Name: protocol.KickstartPath, Mode: 0o600, Content: kickstart},
		isoeditor.ArchiveFile{Name: trustPath, Mode: 0o644, Content: trusted},
	)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(initrd, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	// The kernel looks for the next archive at a multiple of four bytes.
	if _, err := f.Write(append(make([]byte, (4-st.Size()%4)%4), more...)); err != nil {
		return err
	}
	return f.Close()
}

// goInstaller asks the last time and starts the installer. It returns only when that did not happen.
func (a *agent) goInstaller(ctx context.Context, plan protocol.Installer) error {
	if err := a.fits(plan); err != nil {
		return err
	}
	var yes struct{}
	if err := a.server.post(ctx, protocol.PathInstallerStart, a.bearer(), protocol.InstallRequest{Task: plan.Task}, &yes); err != nil {
		return fmt.Errorf("the boot server did not agree to the start: %w", err)
	}
	a.show(ctx, "Starting the installer of k4all.")
	if _, err := a.run.run(ctx, "systemctl", "kexec"); err != nil {
		return err
	}
	// Nothing else may happen between here and the installer.
	<-ctx.Done()
	return ctx.Err()
}
