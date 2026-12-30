// Package nodeapproval holds the rules for a machine that shall become a node of the k4all cluster that Cloister runs
// on: when a NodeApproval counts, which disk it means, and what Cloister fills into the kickstart. The controller
// follows them before it keeps a machine, and the boot server again each time it gives the machine something.
package nodeapproval

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/media"
)

const (
	// MinMemory is what the installer of k4all needs. A machine sold with 4 GiB shows less to its system.
	MinMemory = 3584 << 20
	// MaxKickstart is far more than any kickstart.
	MaxKickstart = 256 << 10
)

// The words in a kickstart that Cloister fills in when it gives the kickstart out.
const (
	wordURL   = "@CLOISTER_URL@"
	wordCA    = "@CLOISTER_CA@"
	wordToken = "@CLOISTER_TOKEN@"
)

// StartName is the public name of a machine's start: Host.status.start. It follows from the credential of that start,
// which only the boot server's record knows, so nobody can make a Host say that an older start still runs.
func StartName(credentialHash string) string {
	if credentialHash == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("start/v1\n" + credentialHash))
	return hex.EncodeToString(sum[:8])
}

// Ended tells whether the approval's time is over.
func Ended(a *k4allv1.NodeApproval, now time.Time) bool { return !now.Before(a.Spec.ExpiresAt.Time) }

// Refusal is why the machine may not become a node under this approval now, for people to read; empty when it may.
// m is the boot media that the machine started from, nil when it is gone. The caller compares the start with the one
// it trusts: the controller with the Host's status, the boot server with its own record.
func Refusal(h *v1alpha1.Host, a *k4allv1.NodeApproval, m *v1alpha1.BootMedia, now time.Time) string {
	switch {
	case !a.DeletionTimestamp.IsZero():
		return "the approval was taken back"
	case Ended(a, now):
		return "the approval ended at " + a.Spec.ExpiresAt.UTC().Format("2006-01-02 15:04 MST")
	case a.Spec.HostName != h.Name:
		return "the approval is for the host " + a.Spec.HostName
	case !h.DeletionTimestamp.IsZero():
		return "the host is being deleted"
	case h.Status.ClaimedBy != nil:
		return "the machine belongs to the hosted cluster " + h.Status.ClaimedBy.Cluster
	case h.Spec.Approved:
		return "the machine is approved for hosted clusters; take that approval back first (spec.approved of the host)"
	case hoststate.K4allOnDisk(h):
		return "the machine is installed as a node of this cluster already; to install it again, delete its host and start it from a boot media"
	case h.Status.K4all != nil && !hoststate.HeldFor(h, a.UID) && h.Status.K4all.Step != v1alpha1.K4allFailed:
		return "the approval " + h.Status.K4all.Approval + " has this machine already"
	case hoststate.Used(h):
		return "its disk still holds a node of a hosted cluster; let Cloister erase it first, or delete the host and start the machine from a boot media"
	case h.Annotations[hoststate.AnnotationApprovedFor] != "":
		return "the machine is kept for the hosted cluster whose node it ran, " + h.Annotations[hoststate.AnnotationApprovedFor] + "; power it off, delete its host, and start it from a boot media"
	case h.Spec.ReservedFor != "":
		return "the machine is reserved for the hosted cluster " + h.Spec.ReservedFor + "; clear spec.reservedFor of the host first"
	case h.Spec.Maintenance:
		return "the machine is in maintenance"
	case m == nil || media.Revoked(m):
		return "the boot media that the machine started from was revoked or deleted; start it from another one"
	case len(m.Spec.SSHAuthorizedKeys) > 0:
		// The live system holds the join data for a moment, and whoever can sign in to it could read them.
		return "the boot media lets holders of an SSH key sign in to the machine, who could read this cluster's join data; start it from a media without sshAuthorizedKeys"
	case h.Status.Inventory == nil:
		return "the machine has not reported its hardware"
	case h.Status.Inventory.Memory.Value() < MinMemory:
		return fmt.Sprintf("the machine has %d MiB of memory, and the installer of k4all needs 4 GiB", h.Status.Inventory.Memory.Value()>>20)
	}
	if _, err := FindDisk(h.Status.Inventory.Disks, a.Spec.Disk); err != nil {
		return err.Error()
	}
	return ""
}

// FindDisk finds the approved disk and refuses any other: the name must lead to it, and the serial number and the size
// must be those that were approved.
func FindDisk(disks []v1alpha1.HostDisk, want k4allv1.ApprovedDisk) (v1alpha1.HostDisk, error) {
	for _, d := range disks {
		if want.Path == "" || d.ByID != want.Path && !slices.Contains(d.Aliases, want.Path) {
			continue
		}
		switch {
		case d.Serial != want.Serial:
			return v1alpha1.HostDisk{}, fmt.Errorf("the disk at %s has the serial number %q and not %q: it is not the disk that was approved, so it stays untouched", want.Path, d.Serial, want.Serial)
		case d.Size.Value() != want.Bytes:
			return v1alpha1.HostDisk{}, fmt.Errorf("the disk at %s has %d bytes and not %d: it is not the disk that was approved, so it stays untouched", want.Path, d.Size.Value(), want.Bytes)
		case d.Size.Value() < hoststate.MinDiskBytes:
			return v1alpha1.HostDisk{}, fmt.Errorf("the disk at %s is smaller than 20 GB", want.Path)
		}
		return d, nil
	}
	return v1alpha1.HostDisk{}, fmt.Errorf("the disk %s is not in this machine", want.Path)
}

// CheckKickstart refuses a kickstart that could not report. It reads nothing else of it, and its error quotes nothing.
func CheckKickstart(kickstart []byte) error {
	if len(kickstart) == 0 {
		return fmt.Errorf("the Secret has no kickstart under the key %q", k4allv1.KickstartKey)
	}
	if len(kickstart) > MaxKickstart {
		return fmt.Errorf("the kickstart is larger than %d KiB", MaxKickstart>>10)
	}
	for _, word := range []string{wordURL, wordCA, wordToken} {
		if !bytes.Contains(kickstart, []byte(word)) {
			return fmt.Errorf("the kickstart has no %s, so its installer could not report", word)
		}
	}
	return nil
}

// Fill puts the boot server's address, its CA and the one-time token into a kickstart.
func Fill(kickstart []byte, url string, ca []byte, token string) []byte {
	for word, value := range map[string]string{wordURL: url, wordCA: base64.StdEncoding.EncodeToString(ca), wordToken: token} {
		kickstart = bytes.ReplaceAll(kickstart, []byte(word), []byte(value))
	}
	return kickstart
}
