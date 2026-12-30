package bootserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

// writeSeenAfter spares the API server: a machine reports every 10 seconds, its Host is written once a minute.
const writeSeenAfter = 45 * time.Second

// report takes what happened on a machine and answers with what it must do.
func (s *server) report(ctx context.Context, h *v1alpha1.Host, record hostrecord.Record, q protocol.Report) (protocol.Instruction, error) {
	var none protocol.Instruction
	if record.DiskOnly {
		// Nothing this machine says is written down: it may be anybody who knows the serial numbers of a node.
		return instruct(h, record, nil), nil
	}
	if h.Status.K4all != nil {
		return s.reportK4all(ctx, h, record, q)
	}
	waiting, err := hostrecord.LoadInstall(ctx, s.Client, h)
	if err != nil {
		return none, err
	}
	if q.Event == protocol.EventWritten || q.Event == protocol.EventWiped {
		// The event decides about a disk and about what comes next: it must be about the task the machine was given.
		if record.Task == "" || q.Task != record.Task {
			return none, refuse(http.StatusConflict, "this report is about another task")
		}
	}
	if q.Event == protocol.EventWritten {
		// The pool gave the host back while the disk was being written: the machine must not start that node.
		if reason := hoststate.InstallReason(h); reason != hoststate.ReasonInstalling && reason != hoststate.ReasonWritten {
			return none, refuse(http.StatusConflict, "the node is not wanted any more")
		}
	}
	apply := func(h *v1alpha1.Host) {
		if q.Inventory != nil {
			inventory := clean(*q.Inventory)
			h.Status.Inventory = &inventory
		}
		// The agent installs in one go and sends nothing but events about its task until it is done. A plain
		// report in the middle of an installation means that it is not installing: either the answer with its
		// node's data got lost (then it asks again), or it had the data and lost it, with its disk half written.
		if q.Event == "" && hoststate.InstallReason(h) == hoststate.ReasonInstalling && !fetchable(h, record, waiting) {
			hoststate.Failed(h, "The machine stopped in the middle of its installation.")
		}
		if q.Task != "" && q.Task == record.Task {
			switch q.Event {
			case protocol.EventProgress:
				hoststate.Progress(h, q.Progress)
			case protocol.EventWritten:
				hoststate.Written(h)
			case protocol.EventFailed:
				hoststate.Failed(h, text(q.Message))
			case protocol.EventWiped:
				// Believed only as far as it goes: a host whose approval is suspended stays with its old cluster.
				if hoststate.MustWipe(h) && hoststate.MayErase(h) {
					hoststate.Wiped(h)
				}
			case protocol.EventWipeFailed:
				hoststate.WipeFailed(h, text(q.Message))
			}
		}
	}
	preview := h.DeepCopy()
	apply(preview)
	hoststate.SetPhase(preview, s.now())
	if h.Status.LastSeen == nil || s.now().Sub(h.Status.LastSeen.Time) > writeSeenAfter || !equality.Semantic.DeepEqual(preview.Status, h.Status) {
		if err := s.changeStatus(ctx, h, func(h *v1alpha1.Host) { apply(h); s.seen(h) }); err != nil {
			return none, err
		}
	}
	if q.Event == protocol.EventWritten {
		// This start of the machine ends here. Without a credential, the next one can enrol at once.
		if err := hostrecord.Change(ctx, s.Client, h, func(r *hostrecord.Record) { r.CredentialHash = "" }); err != nil {
			return none, err
		}
	}
	if waiting != nil && q.Event != "" && q.Task == record.Task && waiting.Task == q.Task {
		// The machine has its node's data for sure: nobody needs it here any more.
		if err := hostrecord.TakeInstall(ctx, s.Client, h, q.Task); err != nil && !errors.Is(err, hostrecord.ErrTaken) {
			return none, err
		}
		waiting = nil
	}
	return instruct(h, record, waiting), nil
}

// instruct says what a machine must do next. Everything that can erase a disk passes here and again in install.
func instruct(h *v1alpha1.Host, record hostrecord.Record, waiting *hostrecord.Install) protocol.Instruction {
	wait := protocol.Instruction{Action: protocol.ActionWait, Message: h.Status.Message}
	if !h.DeletionTimestamp.IsZero() {
		return wait
	}
	if hoststate.MustWipe(h) {
		if !hoststate.MayErase(h) {
			return wait
		}
		if record.Disk == nil {
			wait.Message = "Cloister does not know any more which disk holds the old node. Erase it by hand, then set wipeOnRelease to false on the host."
			return wait
		}
		return protocol.Instruction{Action: protocol.ActionWipe, Message: h.Status.Message, Task: record.Task, Disk: record.Disk}
	}
	if hoststate.K4allOnDisk(h) && record.Disk != nil {
		return startFromDisk(record)
	}
	switch hoststate.InstallReason(h) {
	case hoststate.ReasonClaimed:
		if installable(h, waiting) {
			return protocol.Instruction{Action: protocol.ActionInstall, Message: h.Status.Message, Task: waiting.Task}
		}
	case hoststate.ReasonInstalling:
		// The answer with its node's data did not arrive: it asks for it again.
		if fetchable(h, record, waiting) {
			return protocol.Instruction{Action: protocol.ActionInstall, Message: h.Status.Message, Task: waiting.Task}
		}
	case hoststate.ReasonWritten:
		if record.Disk != nil {
			return startFromDisk(record)
		}
	}
	return wait
}

func startFromDisk(record hostrecord.Record) protocol.Instruction {
	return protocol.Instruction{Action: protocol.ActionBootDisk, Task: record.Task, Disk: record.Disk,
		Message: "This machine is installed. Starting the node from its disk: remove the boot media, or put the disk first in the boot order."}
}

// installable is the one rule for giving out bootstrap data and erasing a disk: the host is approved for the
// cluster, a pool claimed it, nothing was given out for this claim yet, and the data was made for this very claim.
func installable(h *v1alpha1.Host, waiting *hostrecord.Install) bool {
	return h.DeletionTimestamp.IsZero() && h.Status.ClaimedBy != nil &&
		hoststate.MayServe(h, hoststate.ClusterKey(*h.Status.ClaimedBy)) &&
		hoststate.InstallReason(h) == hoststate.ReasonClaimed &&
		waiting != nil && waiting.Task != "" && waiting.Claim == *h.Status.ClaimedBy
}

// fetchable tells whether the machine may have the same node's data a second time: the installation began for this
// very claim and task, and the machine has not said a word about it yet. The answer to its first request can get
// lost on a slow network, and without this the host would wait in Installing until its pool gives it up. Nothing new
// goes out: the same data to the same credential, to a disk that was chosen already.
func fetchable(h *v1alpha1.Host, record hostrecord.Record, waiting *hostrecord.Install) bool {
	return h.DeletionTimestamp.IsZero() && h.Status.ClaimedBy != nil &&
		hoststate.MayServe(h, hoststate.ClusterKey(*h.Status.ClaimedBy)) &&
		hoststate.InstallReason(h) == hoststate.ReasonInstalling &&
		waiting != nil && waiting.Task != "" && waiting.Claim == *h.Status.ClaimedBy &&
		record.Task == waiting.Task && record.Disk != nil
}

// install gives a machine its node. The data stays until the machine's first word about the installation (report),
// so that an answer that got lost can be asked for again.
func (s *server) install(ctx context.Context, h *v1alpha1.Host, record hostrecord.Record, q protocol.InstallRequest) (protocol.Installation, error) {
	var none protocol.Installation
	waiting, err := hostrecord.LoadInstall(ctx, s.Client, h)
	if err != nil {
		return none, err
	}
	if fetchable(h, record, waiting) && q.Task == waiting.Task {
		s.Log.Info("installation asked for again", "host", h.Name, "cluster", h.Status.ClaimedBy.Cluster, "disk", record.Disk.Name)
		return protocol.Installation{Task: waiting.Task, Disk: *record.Disk, Ignition: waiting.Ignition}, nil
	}
	if !installable(h, waiting) || q.Task != waiting.Task {
		return none, refuse(http.StatusConflict, "there is nothing to install on this machine now")
	}
	chosen, err := hoststate.ChooseDisk(h.Status.Inventory, h.Spec.InstallDisk, waiting.Disk)
	if err != nil {
		// Somebody changed the choice after the claim. The pool gives the host back and looks for another one.
		if err := s.changeStatus(ctx, h, func(h *v1alpha1.Host) { hoststate.Failed(h, err.Error()) }); err != nil {
			return none, err
		}
		return none, refuse(http.StatusConflict, err.Error())
	}
	disk := protocol.Disk{Name: chosen.Name, ByID: chosen.ByID, Bytes: chosen.Size.Value()}

	// First the note of which disk it is, so that it can be erased later whatever happens in between.
	if err := hostrecord.Change(ctx, s.Client, h, func(r *hostrecord.Record) { r.Task, r.Disk = waiting.Task, &disk }); err != nil {
		return none, err
	}
	// This write is the gate: it carries the version of the Host all the checks above were made on. A second
	// request, a withdrawn approval or a release in between makes it fail, and nothing is given out.
	hoststate.Installing(h, disk.Name)
	s.seen(h)
	hoststate.SetPhase(h, s.now())
	if err := s.Client.Status().Update(ctx, h); err != nil {
		if apierrors.IsConflict(err) {
			return none, refuse(http.StatusConflict, "the host changed a moment ago; ask again")
		}
		return none, err
	}
	// The data must still be the one all of this was decided on: the pool replaces it when the host's settings change.
	still, err := hostrecord.LoadInstall(ctx, s.Client, h)
	if err == nil && (still == nil || still.Task != waiting.Task) {
		err = hostrecord.ErrTaken
	}
	if err != nil {
		_ = s.changeStatus(ctx, h, func(h *v1alpha1.Host) {
			hoststate.Failed(h, "Cloister could not hand over the node's bootstrap data.")
		})
		return none, err
	}
	s.Log.Info("installation started", "host", h.Name, "cluster", h.Status.ClaimedBy.Cluster, "disk", disk.Name)
	return protocol.Installation{Task: waiting.Task, Disk: disk, Ignition: waiting.Ignition}, nil
}
