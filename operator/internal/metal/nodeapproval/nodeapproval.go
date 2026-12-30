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
	"regexp"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/types"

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

// Start is what the boot server's own record says of the machine's present start.
type Start struct {
	From     v1alpha1.HostStartedFrom
	MediaUID types.UID
}

// console is the one kernel argument of a boot media that opens nothing on the machine.
var console = regexp.MustCompile(`\Aconsole=[A-Za-z0-9,._:-]+\z`)

// Refusal is why the machine may not become a node under this approval now, for people to read; empty when it may.
// m is the boot media that has the name of the one that the machine started from, nil when there is none. The caller
// compares the start with the one it trusts: the controller with the Host's status, the boot server with its own record.
func Refusal(h *v1alpha1.Host, a *k4allv1.NodeApproval, start Start, m *v1alpha1.BootMedia, now time.Time) string {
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
	case m.UID != start.MediaUID:
		return "the boot media that the machine started from was deleted, and another one has its name; start the machine from that one"
	case m.Generation > 1:
		// What the machine runs is what the media was when somebody downloaded it.
		return "the boot media was changed since it was made, so nobody can tell what the machine started; make a new one, and start the machine from it"
	case slices.ContainsFunc(m.Spec.KernelArguments, func(k string) bool { return !console.MatchString(k) }):
		return "the boot media has kernel arguments that can open the machine to others, who could read this cluster's join data; start it from a media with console= only"
	case start.From == "":
		return "Cloister does not know how the machine started; start it from a boot media again"
	case start.From == v1alpha1.StartedFromNetwork && !a.Spec.AllowNetworkStart:
		return "the machine started over the network, where somebody on the way can change what it runs, and it would get this cluster's join data; start it from a media that you downloaded, or say in the request that a start over the network is wanted"
	case start.From == v1alpha1.StartedFromBaseboard && !a.Spec.AllowNetworkStart:
		return "the machine was started through its baseboard controller, which fetches the boot media over the network and cannot check where it comes from, and the machine would get this cluster's join data; start it from a media that you downloaded, or say in the request that a start over the network is wanted"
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

const byPath = "/dev/disk/by-path/"

// twin tells whether a and b cannot be told apart by what a name under /dev/disk/by-id is made of. Two namespaces of one
// NVMe drive are such a pair, and so are disks in cheap USB cases: udev makes one name of it, and it leads to one of the
// two, not always the same.
func twin(a, b v1alpha1.HostDisk) bool {
	return a.Name != b.Name && a.Serial == b.Serial && a.Size.Cmp(b.Size) == 0
}

// FindDisk finds the approved disk and refuses any other: the name must lead to it, it must be a name that no other disk
// can take over, and the serial number and the size must be those that were approved.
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
		case !strings.HasPrefix(want.Path, byPath) && slices.ContainsFunc(disks, func(other v1alpha1.HostDisk) bool { return twin(d, other) }):
			return v1alpha1.HostDisk{}, fmt.Errorf("another disk of the machine has the same serial number and size, so %s can lead to either of them after the next start; choose the disk by its name under /dev/disk/by-path", want.Path)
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
