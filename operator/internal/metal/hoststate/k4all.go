package hoststate

import (
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// The way of a machine into the k4all cluster that Cloister runs on.
//
// It has a claim of its own (status.k4all) and shares nothing with the claims of pools: no approval of a Host counts
// for it, and Cloister never erases such a machine afterwards. The machine leaves this way when its approval ends
// before anything was given to it, when it starts from a boot media again after an installation that failed, or when
// somebody deletes the Host.

const (
	// FirstWordWithin is how long the installer may take from its start to its first word: it fetches 1 GB first.
	FirstWordWithin = 10 * time.Minute
	// NextWordWithin is how long it may be silent after that. The kickstart reports every 30 seconds.
	NextWordWithin = 20 * time.Minute
	// UnheardWithin is how long an installation may go on while no boot server listens.
	UnheardWithin = 6 * time.Hour
)

// K4allStep is how far the machine is, empty when it is not on this way.
func K4allStep(h *v1alpha1.Host) v1alpha1.K4allStep {
	if h.Status.K4all == nil {
		return ""
	}
	return h.Status.K4all.Step
}

// K4allOnDisk tells whether the machine is installed as a node of the k4all cluster.
func K4allOnDisk(h *v1alpha1.Host) bool {
	s := K4allStep(h)
	return s == v1alpha1.K4allInstalled || s == v1alpha1.K4allJoined
}

// K4allUnderWay tells whether the machine has its join data and may be writing its disk now.
func K4allUnderWay(h *v1alpha1.Host) bool {
	s := K4allStep(h)
	return s == v1alpha1.K4allFetched || s == v1alpha1.K4allStarting || s == v1alpha1.K4allInstalling
}

// K4allKeeps tells whether the machine is a node of the k4all cluster or becomes one.
func K4allKeeps(h *v1alpha1.Host) bool {
	s := K4allStep(h)
	return s != "" && s != v1alpha1.K4allFailed
}

// NodeOnDisk tells whether the machine was installed, for whichever cluster, and must start from its disk.
func NodeOnDisk(h *v1alpha1.Host) bool {
	return InstallReason(h) == ReasonWritten || K4allOnDisk(h)
}

// TakeForK4all keeps the host for one approval. The caller has checked that it is free, and writes it with the
// resource version it read: of two that want the host one wins.
func TakeForK4all(h *v1alpha1.Host, approval string, uid types.UID, release string, now time.Time) {
	h.Status.K4all = &v1alpha1.K4allClaim{
		Approval: approval, ApprovalUID: uid, Release: release, Step: v1alpha1.K4allAccepted, Since: metav1.NewTime(now),
	}
	h.Status.Progress = 0
}

// HeldFor tells whether the host is kept for this very approval.
func HeldFor(h *v1alpha1.Host, uid types.UID) bool {
	return h.Status.K4all != nil && h.Status.K4all.ApprovalUID == uid
}

// LeaveK4all frees a host whose way ended before its disk was written. It tells whether the host changed.
func LeaveK4all(h *v1alpha1.Host) bool {
	if s := K4allStep(h); s != v1alpha1.K4allAccepted && s != v1alpha1.K4allFailed {
		return false
	}
	h.Status.K4all, h.Status.Progress = nil, 0
	return true
}

// StartOver frees a host that started from a boot media again: whatever was under way is over. A machine that is
// installed stays.
func StartOver(h *v1alpha1.Host) {
	if h.Status.K4all != nil && !K4allOnDisk(h) {
		h.Status.K4all, h.Status.Progress = nil, 0
	}
}

// next lists the steps that may follow each other. Everything else is a report that came too late.
var next = map[v1alpha1.K4allStep][]v1alpha1.K4allStep{
	v1alpha1.K4allAccepted:   {v1alpha1.K4allFetched, v1alpha1.K4allFailed},
	v1alpha1.K4allFetched:    {v1alpha1.K4allStarting, v1alpha1.K4allFailed},
	v1alpha1.K4allStarting:   {v1alpha1.K4allInstalling, v1alpha1.K4allFailed},
	v1alpha1.K4allInstalling: {v1alpha1.K4allInstalled, v1alpha1.K4allFailed, v1alpha1.K4allJoined},
	v1alpha1.K4allInstalled:  {v1alpha1.K4allJoined},
	// The installer's last words can get lost. A node that is Ready proves more than they do.
	v1alpha1.K4allFailed: {v1alpha1.K4allJoined},
}

// K4allGo takes the next step. It tells whether that step may follow the present one; if not, nothing changes.
func K4allGo(h *v1alpha1.Host, step v1alpha1.K4allStep, message string, now time.Time) bool {
	c := h.Status.K4all
	if c == nil {
		return false
	}
	for _, s := range next[c.Step] {
		if s != step {
			continue
		}
		c.Step, c.Since = step, metav1.NewTime(now)
		c.Message = short(message)
		if step == v1alpha1.K4allInstalled {
			h.Status.Progress = 100
		}
		return true
	}
	return false
}

// K4allJoin records that the machine runs a Ready node of the k4all cluster. Only the word of k4all's operator in the
// approval (NodeReady) counts for it. It tells whether the host changed.
func K4allJoin(h *v1alpha1.Host, node string, now time.Time) bool {
	if !K4allGo(h, v1alpha1.K4allJoined, "It runs the node "+node+" of the cluster that Cloister runs on.", now) {
		return false
	}
	h.Status.K4all.NodeName, h.Status.Progress = node, 100
	return true
}

// K4allSay changes what people read about the present step.
func K4allSay(h *v1alpha1.Host, message string) {
	if h.Status.K4all != nil {
		h.Status.K4all.Message = short(message)
	}
}

// StopSilentK4all fails an installation that has not said a word for too long. Only the boot server can tell, because
// only it hears the machines: listening is since when it does, and no silence began before. It tells whether the host
// changed.
func StopSilentK4all(h *v1alpha1.Host, listening, now time.Time) bool {
	c := h.Status.K4all
	if c == nil {
		return false
	}
	last, limit, what := c.Since.Time, FirstWordWithin, "The installer did not say that it started"
	switch c.Step {
	case v1alpha1.K4allFetched, v1alpha1.K4allStarting:
	case v1alpha1.K4allInstalling:
		limit, what = NextWordWithin, "The installer stopped talking"
		if h.Status.LastSeen != nil && h.Status.LastSeen.After(last) {
			last = h.Status.LastSeen.Time
		}
	default:
		return false
	}
	if listening.After(last) {
		last = listening
	}
	if now.Sub(last) <= limit {
		return false
	}
	return K4allGo(h, v1alpha1.K4allFailed, fmt.Sprintf("%s within %d minutes. Look at the machine's screen.", what, int(limit.Minutes())), now)
}

// StopUnheardK4all fails an installation that no boot server has listened to for hours: nobody else would ever end it.
// It tells whether the host changed.
func StopUnheardK4all(h *v1alpha1.Host, now time.Time) bool {
	if !K4allUnderWay(h) {
		return false
	}
	last := h.Status.K4all.Since.Time
	if h.Status.LastSeen != nil && h.Status.LastSeen.After(last) {
		last = h.Status.LastSeen.Time
	}
	if now.Sub(last) <= UnheardWithin {
		return false
	}
	return K4allGo(h, v1alpha1.K4allFailed, fmt.Sprintf("Nothing was heard of the installation for %d hours. Is the boot server running? Look at the machine's screen.", int(UnheardWithin.Hours())), now)
}

func deriveK4all(h *v1alpha1.Host, now time.Time) (v1alpha1.HostPhase, string) {
	c := h.Status.K4all
	or := func(otherwise string) string {
		if c.Message != "" {
			return c.Message
		}
		return otherwise
	}
	switch c.Step {
	case v1alpha1.K4allFetched, v1alpha1.K4allStarting:
		return v1alpha1.HostInstalling, "The machine starts the installer of k4all " + c.Release + "."
	case v1alpha1.K4allInstalling:
		return v1alpha1.HostInstalling, or("Installing k4all " + c.Release + ".")
	case v1alpha1.K4allInstalled:
		return v1alpha1.HostRebooting, "k4all " + c.Release + " is installed. The machine starts from its disk and waits for its node in this cluster. " + howToInstallAnew
	case v1alpha1.K4allJoined:
		return v1alpha1.HostJoined, or("It runs a node of the cluster that Cloister runs on.")
	case v1alpha1.K4allFailed:
		return v1alpha1.HostFailed, "k4all was not installed: " + c.Message
	}
	if Silent(h, now) {
		return v1alpha1.HostOffline, "Approved as a node of the cluster that Cloister runs on, but the machine stopped answering. Nothing was erased."
	}
	return v1alpha1.HostClaimed, or("Approved as a node of the cluster that Cloister runs on.")
}

const howToInstallAnew = "To install it again, delete this host and start the machine from a boot media."

func short(s string) string {
	if r := []rune(s); len(r) > 1000 {
		return string(r[:1000])
	}
	return s
}
