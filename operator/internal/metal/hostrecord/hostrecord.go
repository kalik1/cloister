// Package hostrecord keeps what Cloister knows of a host and people need not see, in two Secrets of
// cloister-system: the record (the hash of the machine's credential, the disk that was written) and the install
// (the node's bootstrap data, from the claim until the machine takes it).
package hostrecord

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

// Record is the server's memory of a machine.
type Record struct {
	// CredentialHash of the running live system. Empty: none may report.
	CredentialHash string `json:"credentialHash,omitempty"`
	// DiskOnly: the credential was given to a start of a machine that is installed already. It is good for being
	// sent on to the disk and for nothing else, and it ends when the host is given back.
	DiskOnly bool `json:"diskOnly,omitempty"`
	// Task is the last installation's id, and Disk where it wrote: the only disk a release may erase.
	Task string         `json:"task,omitempty"`
	Disk *protocol.Disk `json:"disk,omitempty"`
	// Start is a start from the media that Cloister asked the baseboard controller for and that has not enrolled
	// yet.
	Start *Start `json:"start,omitempty"`
	// Media is the BootMedia of the running live system, MediaUID the very object, and StartedFrom how the machine came
	// to it.
	Media       string                   `json:"media,omitempty"`
	MediaUID    types.UID                `json:"mediaUID,omitempty"`
	StartedFrom v1alpha1.HostStartedFrom `json:"startedFrom,omitempty"`
	// Installer is the installer of k4all that the machine was given last.
	Installer *Installer `json:"installer,omitempty"`
}

// Installer may report about one installation of k4all.
type Installer struct {
	ApprovalUID types.UID `json:"approvalUID"`
	TokenHash   string    `json:"tokenHash"`
}

// Start is good for one enrolment: the ISO of that start carries its nonce, and the machine was off when the ISO
// went into its drive, so the first to show the nonce is the live system and nothing else.
type Start struct {
	Nonce   string    `json:"nonce"`
	Expires time.Time `json:"expires"`
	// Enrolled: a machine enrolled with the nonce, and has not used its credential yet. Until it does, it may
	// enrol again: the answer with the credential can get lost on the way, and the nonce is all the machine has.
	// Its first request with the credential ends the start, long before a node could read the ISO.
	Enrolled bool `json:"enrolled,omitempty"`
}

// Is tells whether this is the start with that nonce, and still in time.
func (s *Start) Is(nonce string, now time.Time) bool {
	return s != nil && s.Nonce != "" && s.Nonce == nonce && now.Before(s.Expires)
}

// Install is a node waiting to be installed.
type Install struct {
	Task string `json:"task"`
	// Claim it was made for: data of an older claim is never given out.
	Claim v1alpha1.HostClaim `json:"claim"`
	// Disk the pool wants, "" for the host's choice.
	Disk string `json:"disk,omitempty"`
	// Ignition of the node, with its join token.
	Ignition []byte `json:"ignition"`

	// Approval and Kickstart are for a node of the k4all cluster, in place of Claim, Disk and Ignition.
	Approval  *Approval `json:"approval,omitempty"`
	Kickstart []byte    `json:"kickstart,omitempty"`
}

// Approval is the version of a NodeApproval that a kickstart was left for.
type Approval struct {
	UID        types.UID `json:"uid"`
	Generation int64     `json:"generation"`
}

// For tells whether the kickstart was left for this very version of an approval.
func (in *Install) For(uid types.UID, generation int64) bool {
	return in != nil && in.Task != "" && in.Approval != nil && *in.Approval == Approval{uid, generation} && len(in.Kickstart) > 0
}

// ErrTaken means that somebody else took or replaced the bootstrap data.
var ErrTaken = errors.New("the node's bootstrap data was taken or replaced")

// Load reads a host's record. A host without one has an empty record.
func Load(ctx context.Context, c client.Reader, h *v1alpha1.Host) (Record, error) {
	b, err := records.read(ctx, c, h)
	if err != nil {
		return Record{}, err
	}
	return parseRecord(h, b)
}

func parseRecord(h *v1alpha1.Host, b []byte) (Record, error) {
	r := Record{}
	if b == nil {
		return r, nil
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("the record of the host %s in the Secret %s is damaged: %w", h.Name, RecordsSecret, err)
	}
	return r, nil
}

// Change reads, changes and writes a host's record.
func Change(ctx context.Context, c client.Client, h *v1alpha1.Host, change func(*Record)) error {
	return records.change(ctx, c, h, func(old []byte) ([]byte, error) {
		r, err := parseRecord(h, old)
		if err != nil {
			return nil, err
		}
		change(&r)
		return json.Marshal(r)
	})
}

// LoadInstall reads the bootstrap data that waits for a host; nil when there is none.
func LoadInstall(ctx context.Context, c client.Reader, h *v1alpha1.Host) (*Install, error) {
	b, err := installs.read(ctx, c, h)
	if err != nil || b == nil {
		return nil, err
	}
	return parseInstall(h, b)
}

func parseInstall(h *v1alpha1.Host, b []byte) (*Install, error) {
	in := &Install{}
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err == nil {
		if b, err = io.ReadAll(z); err == nil {
			err = json.Unmarshal(b, in)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("the installation of the host %s in the Secret %s is damaged: %w", h.Name, InstallsSecret, err)
	}
	return in, nil
}

// SaveInstall leaves bootstrap data for a host, in place of what waited before.
func SaveInstall(ctx context.Context, c client.Client, h *v1alpha1.Host, in Install) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	// Compressed, a hundred waiting nodes fit in the one Secret.
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	if _, err := z.Write(b); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	return installs.change(ctx, c, h, func([]byte) ([]byte, error) { return packed.Bytes(), nil })
}

// TakeInstall removes the bootstrap data of one task. Of two that try, one gets ErrTaken.
func TakeInstall(ctx context.Context, c client.Client, h *v1alpha1.Host, task string) error {
	return installs.change(ctx, c, h, func(old []byte) ([]byte, error) {
		if old == nil {
			return nil, ErrTaken
		}
		in, err := parseInstall(h, old)
		if err != nil {
			return nil, err
		}
		if in.Task != task {
			return nil, ErrTaken
		}
		return nil, nil
	})
}

// DeleteInstall removes bootstrap data nobody may have any more. It is fine when there is none.
func DeleteInstall(ctx context.Context, c client.Client, h *v1alpha1.Host) error {
	return installs.change(ctx, c, h, func([]byte) ([]byte, error) { return nil, nil })
}

// DropKickstart removes the kickstart that waits for a host under an approval, and leaves any other data alone.
func DropKickstart(ctx context.Context, c client.Client, h *v1alpha1.Host, approval types.UID) error {
	return installs.change(ctx, c, h, func(old []byte) ([]byte, error) {
		if old == nil {
			return nil, nil
		}
		in, err := parseInstall(h, old)
		if err != nil {
			return nil, err
		}
		if in.Approval == nil || in.Approval.UID != approval {
			return old, nil
		}
		return nil, nil
	})
}

// Forget removes everything about a host that is deleted.
func Forget(ctx context.Context, c client.Client, h *v1alpha1.Host) error {
	if err := DeleteInstall(ctx, c, h); err != nil {
		return err
	}
	return records.change(ctx, c, h, func([]byte) ([]byte, error) { return nil, nil })
}
