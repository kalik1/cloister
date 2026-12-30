// Package hoststate is the life of a physical machine in Cloister: who may claim it, what may happen to its disk,
// and the phase people see. The boot server, the controllers and the metal driver change a Host only through it.
//
// The phase is derived, never an input: the truth is in status.claimedBy and the conditions.
package hoststate

import (
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Condition types of a Host.
const (
	// ConditionInstalled follows the installation of the claim; its reason is one of the Reason constants.
	ConditionInstalled = "Installed"
	// ConditionJoined is True once the node is in its hosted cluster.
	ConditionJoined = "Joined"
	// ConditionClean is False while the disk still holds the node of an earlier claim.
	ConditionClean = "Clean"
	// ConditionLastInstallFailed is True from a failed installation until a good one.
	ConditionLastInstallFailed = "LastInstallFailed"
	// ConditionBMC says whether the baseboard controller answers.
	ConditionBMC = "BMCReady"
)

// Reasons of ConditionInstalled.
const (
	// ReasonClaimed: nothing was given to the machine yet, and its disk is untouched.
	ReasonClaimed = "Claimed"
	// ReasonInstalling: the machine has its bootstrap data and may have erased its disk.
	ReasonInstalling = "Installing"
	ReasonWritten    = "Written"
	ReasonFailed     = "Failed"

	reasonWipeFailed = "WipeFailed"
)

const (
	// OfflineAfter is how long a live system may be silent. The agent reports every 10 seconds.
	OfflineAfter = 3 * time.Minute
	// RetryAfterFailure keeps a machine that failed an installation away from the pools for a while, so that a
	// broken disk does not eat one node after the other.
	RetryAfterFailure = 10 * time.Minute
)

// Silent tells whether the agent has not reported for too long.
func Silent(h *v1alpha1.Host, now time.Time) bool {
	return h.Status.LastSeen == nil || now.Sub(h.Status.LastSeen.Time) > OfflineAfter
}

// InstallReason is the reason of ConditionInstalled, empty without a claim.
func InstallReason(h *v1alpha1.Host) string {
	if h.Status.ClaimedBy == nil {
		return ""
	}
	if c := meta.FindStatusCondition(h.Status.Conditions, ConditionInstalled); c != nil {
		return c.Reason
	}
	return ReasonClaimed
}

// MustWipe tells whether the disk holds an old node that has to be erased first.
func MustWipe(h *v1alpha1.Host) bool {
	return h.Status.ClaimedBy == nil && h.Status.K4all == nil && Used(h) && (h.Spec.WipeOnRelease == nil || *h.Spec.WipeOnRelease)
}

// Claim gives a free host to a machine.
func Claim(h *v1alpha1.Host, claim v1alpha1.HostClaim) {
	h.Status.ClaimedBy = &claim
	h.Status.Progress = 0
	set(h, ConditionInstalled, metav1.ConditionFalse, ReasonClaimed, "Waiting for the machine to ask for its installation.")
	set(h, ConditionJoined, metav1.ConditionFalse, "Waiting", "The node has not joined yet.")
}

// Release takes the host back. Installing marked the disk as not clean; the disk of a host whose installation never
// began is as it was before.
func Release(h *v1alpha1.Host) {
	h.Status.ClaimedBy = nil
	h.Status.Progress = 0
	meta.RemoveStatusCondition(&h.Status.Conditions, ConditionInstalled)
	meta.RemoveStatusCondition(&h.Status.Conditions, ConditionJoined)
	if Used(h) {
		set(h, ConditionClean, metav1.ConditionFalse, "OldNode", "The disk holds the node of an earlier pool.")
	}
}

// Installing records that the bootstrap data goes out now. It is the only step from Claimed to Installing: the
// caller writes it with the resource version it read, so only one request can ever win.
func Installing(h *v1alpha1.Host, disk string) {
	h.Status.Progress = 0
	set(h, ConditionInstalled, metav1.ConditionFalse, ReasonInstalling, "Installing on "+disk+".")
	set(h, ConditionClean, metav1.ConditionFalse, "NewNode", "The disk holds a node.")
}

// Progress of a running installation, 0 to 100.
func Progress(h *v1alpha1.Host, percent int32) {
	if InstallReason(h) == ReasonInstalling {
		h.Status.Progress = min(max(percent, h.Status.Progress, 0), 100)
	}
}

// Written records that the disk is written and the machine restarts.
func Written(h *v1alpha1.Host) {
	if InstallReason(h) == ReasonInstalling {
		h.Status.Progress = 100
		set(h, ConditionInstalled, metav1.ConditionTrue, ReasonWritten, "The disk is written.")
	}
}

// Failed records why the installation did not work.
func Failed(h *v1alpha1.Host, message string) {
	if r := InstallReason(h); r == ReasonInstalling || r == ReasonClaimed {
		set(h, ConditionInstalled, metav1.ConditionFalse, ReasonFailed, message)
		set(h, ConditionLastInstallFailed, metav1.ConditionTrue, "InstallFailed", message)
	}
}

// Joined records that the node is in its cluster.
func Joined(h *v1alpha1.Host, node string) {
	set(h, ConditionJoined, metav1.ConditionTrue, "NodeJoined", "It runs the node "+node+".")
	meta.RemoveStatusCondition(&h.Status.Conditions, ConditionLastInstallFailed)
}

// Wiped records that the old node is gone from the disk.
func Wiped(h *v1alpha1.Host) {
	set(h, ConditionClean, metav1.ConditionTrue, "Wiped", "The old node was erased from the disk.")
}

// WipeFailed records why the old node is still on the disk. The machine tries again.
func WipeFailed(h *v1alpha1.Host, message string) {
	if MustWipe(h) {
		set(h, ConditionClean, metav1.ConditionFalse, reasonWipeFailed, message)
	}
}

// FailedLately returns the failure that keeps the host away from the pools, if there is one.
func FailedLately(h *v1alpha1.Host, now time.Time) (string, bool) {
	c := meta.FindStatusCondition(h.Status.Conditions, ConditionLastInstallFailed)
	if c == nil || c.Status != metav1.ConditionTrue || now.Sub(c.LastTransitionTime.Time) > RetryAfterFailure {
		return "", false
	}
	return c.Message, true
}

// SetPhase derives the phase and its message. It tells whether one of them changed.
func SetPhase(h *v1alpha1.Host, now time.Time) bool {
	phase, message := derive(h, now)
	changed := h.Status.Phase != phase || h.Status.Message != message
	h.Status.Phase, h.Status.Message = phase, message
	return changed
}

func derive(h *v1alpha1.Host, now time.Time) (v1alpha1.HostPhase, string) {
	if h.Status.K4all != nil {
		return deriveK4all(h, now)
	}
	if c := h.Status.ClaimedBy; c != nil {
		return deriveClaimed(h, c, now)
	}
	silent := Silent(h, now)
	if MustWipe(h) {
		switch {
		case !MayErase(h):
			return v1alpha1.HostReleasing, "Its disk still holds an old node, and nothing is erased before somebody approves the host. " + howToVouch
		case silent && h.Spec.BMC != nil:
			return v1alpha1.HostReleasing, "Its disk still holds an old node. Cloister starts the machine from its boot media to erase it."
		case silent:
			return v1alpha1.HostReleasing, "Its disk still holds an old node. Start the machine from a Cloister boot media to erase it."
		}
		if c := meta.FindStatusCondition(h.Status.Conditions, ConditionClean); c.Reason == reasonWipeFailed {
			return v1alpha1.HostReleasing, "The old node could not be erased; trying again: " + c.Message
		}
		return v1alpha1.HostReleasing, "Erasing the old node from its disk."
	}
	switch {
	case h.Spec.Maintenance:
		return v1alpha1.HostMaintenance, "In maintenance: no pool gets it."
	case h.Status.LastSeen == nil:
		return v1alpha1.HostOffline, "The machine never reported. Start it from a Cloister boot media."
	case silent:
		return v1alpha1.HostOffline, "The machine is off, or runs something else. Start it from a Cloister boot media to use it."
	case !h.Spec.Approved && h.Annotations[AnnotationApprovedFor] != "":
		return v1alpha1.HostAvailable, "Ready for " + h.Annotations[AnnotationApprovedFor] + " only, the cluster whose node it ran. For every other cluster: " + howToVouch
	case !h.Spec.Approved && Used(h):
		return v1alpha1.HostDiscovered, "Its disk holds an old node that is kept (wipeOnRelease is false). " + howToVouch
	case !h.Spec.Approved:
		d, err := ChooseDisk(h.Status.Inventory, h.Spec.InstallDisk)
		if err != nil {
			return v1alpha1.HostDiscovered, "Check the hardware, then approve the host. No pool gets it yet: " + err.Error() + "."
		}
		return v1alpha1.HostDiscovered, "Check the hardware, then approve the host. A node will be installed on the disk " + d.Name + ", and everything on it is erased."
	}
	if why, yes := FailedLately(h, now); yes {
		return v1alpha1.HostAvailable, "The last installation failed, so no pool gets it for 10 minutes: " + why
	}
	return v1alpha1.HostAvailable, "Ready for a pool."
}

func deriveClaimed(h *v1alpha1.Host, c *v1alpha1.HostClaim, now time.Time) (v1alpha1.HostPhase, string) {
	installed := meta.FindStatusCondition(h.Status.Conditions, ConditionInstalled)
	if joined := meta.FindStatusCondition(h.Status.Conditions, ConditionJoined); joined != nil && joined.Status == metav1.ConditionTrue {
		return v1alpha1.HostJoined, joined.Message
	}
	switch reason := InstallReason(h); {
	case reason == ReasonFailed:
		return v1alpha1.HostFailed, installed.Message
	case reason == ReasonWritten:
		return v1alpha1.HostRebooting, "The disk is written. The machine restarts, installs Kubernetes and joins " + c.Cluster + "."
	case Silent(h, now):
		return v1alpha1.HostOffline, "The machine stopped answering before its installation was complete."
	case !MayServe(h, ClusterKey(*c)):
		return v1alpha1.HostClaimed, "The machine restarted before its installation. Approve the host again to go on."
	case reason == ReasonInstalling:
		return v1alpha1.HostInstalling, installed.Message
	}
	return v1alpha1.HostClaimed, fmt.Sprintf("Reserved for the pool %s of %s. The installation starts in a moment.", c.Pool, c.Cluster)
}

func set(h *v1alpha1.Host, kind string, status metav1.ConditionStatus, reason, message string) {
	if len(message) > 1024 {
		message = message[:1024]
	}
	meta.SetStatusCondition(&h.Status.Conditions, metav1.Condition{
		Type: kind, Status: status, Reason: reason, Message: message, ObservedGeneration: h.Generation,
	})
}
