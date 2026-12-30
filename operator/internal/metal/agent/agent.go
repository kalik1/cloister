// Package agent is `cloister agent`: it runs on a machine started from a Cloister boot media, puts the machine in
// the inventory, and installs a node on it or erases one when the boot server says so. For a node of the k4all cluster it
// starts k4all's own installer in its place. The live system runs from
// memory; only installing and erasing touch a disk, and only the one disk the server names.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

const (
	reportEvery    = 10 * time.Second
	inventoryEvery = time.Minute
	retryAfter     = 15 * time.Second
	credentialPath = "/run/cloister/credential.json"
)

// Options of the agent.
type Options struct {
	// ConfigPath is the file the boot media left. Empty: protocol.AgentConfigPath.
	ConfigPath string
	Log        *slog.Logger
}

type agent struct {
	log    *slog.Logger
	server *serverClient
	token  string
	hw     hardware
	run    runner
	screen screen

	credentialPath string
	me             protocol.EnrolResponse
	sent           *v1alpha1.HostInventory
	looked         time.Time
	// tried is the last task that started the machine from its disk: one try for each start is enough.
	tried string
}

// Run works until the context ends.
func Run(ctx context.Context, o Options) error {
	if o.ConfigPath == "" {
		o.ConfigPath = protocol.AgentConfigPath
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	b, err := os.ReadFile(o.ConfigPath)
	if err != nil {
		return fmt.Errorf("the agent runs on machines started from a Cloister boot media: %w", err)
	}
	var config protocol.AgentConfig
	if err := json.Unmarshal(b, &config); err != nil {
		return fmt.Errorf("read %s: %w", o.ConfigPath, err)
	}
	server, err := newServerClient(config)
	if err != nil {
		return err
	}
	a := &agent{
		log: o.Log, server: server, token: config.Token, hw: hardware{root: "/", local: server.localAddress}, run: execRunner{log: o.Log},
		screen: screen{path: "/etc/issue.d/30-cloister.issue"}, credentialPath: credentialPath,
	}
	a.restore()
	for ctx.Err() == nil {
		wait := a.step(ctx)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	return nil
}

// step enrols or reports once, does what the answer says, and returns how long to wait.
func (a *agent) step(ctx context.Context) time.Duration {
	if a.me.Credential == "" {
		if err := a.enrol(ctx); err != nil {
			a.show(ctx, "Not in the inventory yet: "+err.Error())
			return retryAfter
		}
	}
	report := protocol.Report{}
	if time.Since(a.looked) > inventoryEvery {
		if inventory := a.hw.inventory(); a.sent == nil || !equality.Semantic.DeepEqual(inventory, *a.sent) {
			report.Inventory = &inventory
		}
		a.looked = time.Now()
	}
	next, err := a.report(ctx, report)
	if err != nil {
		a.show(ctx, "The boot server does not answer: "+err.Error())
		return retryAfter
	}
	if report.Inventory != nil {
		a.sent = report.Inventory
	}
	a.show(ctx, next.Message)
	switch next.Action {
	case protocol.ActionInstall:
		a.install(ctx, next)
	case protocol.ActionWipe:
		return a.wipe(ctx, next)
	case protocol.ActionBootDisk:
		a.bootDisk(ctx, next)
	case protocol.ActionInstaller:
		a.startInstaller(ctx, next)
	}
	return reportEvery
}

func (a *agent) enrol(ctx context.Context) error {
	inventory := a.hw.inventory()
	var me protocol.EnrolResponse
	if err := a.server.post(ctx, protocol.PathEnrol, "", protocol.EnrolRequest{Token: a.token, Inventory: inventory}, &me); err != nil {
		return err
	}
	a.me, a.sent, a.looked = me, &inventory, time.Now()
	a.log.Info("this machine is in the inventory", "host", me.Host)
	if err := a.keep(); err != nil {
		a.log.Warn("could not keep the credential; an agent that restarts has to wait before it can enrol again", "error", err)
	}
	return nil
}

// report sends a report. A credential the server does not know any more is forgotten: the next step enrols again.
func (a *agent) report(ctx context.Context, r protocol.Report) (protocol.Instruction, error) {
	var next protocol.Instruction
	err := a.server.post(ctx, protocol.PathReport, a.bearer(), r, &next)
	if errors.Is(err, errUnauthorized) {
		a.me = protocol.EnrolResponse{}
	}
	return next, err
}

// tell delivers an event that must not get lost: it tries for five minutes. errRefused means the server does not
// agree with the event any more.
func (a *agent) tell(ctx context.Context, r protocol.Report) error {
	for until := time.Now().Add(5 * time.Minute); time.Now().Before(until) && ctx.Err() == nil; {
		_, err := a.report(ctx, r)
		if err == nil || errors.Is(err, errUnauthorized) {
			return nil // the second: an earlier try arrived and only its answer was lost
		}
		if errors.Is(err, errRefused) {
			a.log.Error("the boot server refused a report", "event", r.Event, "error", err)
			return err
		}
		a.log.Error("could not report; trying again", "event", r.Event, "error", err)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
	return errors.New("the boot server did not answer for five minutes")
}

// keep saves the credential in memory, so that an agent that restarts goes on as the same start of the machine.
func (a *agent) keep() error {
	b, err := json.Marshal(a.me)
	if err != nil {
		return err
	}
	return writePrivate(a.credentialPath, b)
}

func (a *agent) restore() {
	if b, err := os.ReadFile(a.credentialPath); err == nil && json.Unmarshal(b, &a.me) != nil {
		a.me = protocol.EnrolResponse{}
	}
}

func (a *agent) show(ctx context.Context, message string) {
	if a.screen.show(ctx, a.run, a.me.Host, message) {
		a.log.Info(message, "host", a.me.Host)
	}
}
