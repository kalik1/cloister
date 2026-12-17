// Package hostrecord keeps what Cloister knows of a host and people need not see, in two Secrets of
// cloister-system: the record (the hash of the machine's credential, the disk that was written) and the install
// (the node's bootstrap data, from the claim until the machine takes it).
package hostrecord

import (
	"context"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

const (
	// LabelHost names the Host a Secret belongs to.
	LabelHost = "cloister.magesgate.com/host"

	recordData   = "record"
	installData  = "install"
	ignitionData = "ignition"
)

// Record is the server's memory of a machine.
type Record struct {
	// CredentialHash of the running live system. Empty: none may report.
	CredentialHash string `json:"credentialHash,omitempty"`
	// Task is the last installation's id, and Disk where it wrote: the only disk a release may erase.
	Task string         `json:"task,omitempty"`
	Disk *protocol.Disk `json:"disk,omitempty"`
}

// Install is a node waiting to be installed.
type Install struct {
	Task string `json:"task"`
	// Claim it was made for: data of an older claim is never given out.
	Claim v1alpha1.HostClaim `json:"claim"`
	// Disk the pool wants, "" for the host's choice.
	Disk string `json:"disk,omitempty"`
	// Ignition of the node, with its join token.
	Ignition []byte `json:"-"`

	read metav1.Preconditions // the Secret it was read from
}

func recordName(host string) string { return "cloister-host-" + host + "-record" }

// InstallSecretName is the Secret with a host's bootstrap data.
func InstallSecretName(host string) string { return "cloister-host-" + host + "-install" }

// Load reads a host's record. A host without one has an empty record.
func Load(ctx context.Context, c client.Reader, h *v1alpha1.Host) (Record, error) {
	r, _, err := load(ctx, c, h)
	return r, err
}

func load(ctx context.Context, c client.Reader, h *v1alpha1.Host) (Record, *corev1.Secret, error) {
	s := &corev1.Secret{}
	err := c.Get(ctx, client.ObjectKey{Namespace: h.Namespace, Name: recordName(h.Name)}, s)
	if apierrors.IsNotFound(err) {
		return Record{}, nil, nil
	}
	if err != nil {
		return Record{}, nil, fmt.Errorf("the record of the host %s: %w", h.Name, err)
	}
	r := Record{}
	if err := json.Unmarshal(s.Data[recordData], &r); err != nil {
		return Record{}, nil, fmt.Errorf("the record of the host %s is damaged: %w", h.Name, err)
	}
	return r, s, nil
}

// Change reads, changes and writes a host's record.
func Change(ctx context.Context, c client.Client, h *v1alpha1.Host, change func(*Record)) error {
	return retry.OnError(retry.DefaultBackoff, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		r, s, err := load(ctx, c, h)
		if err != nil {
			return err
		}
		change(&r)
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if s == nil {
			return c.Create(ctx, secret(h, recordName(h.Name), map[string][]byte{recordData: b}))
		}
		s.Data = map[string][]byte{recordData: b}
		return c.Update(ctx, s)
	})
}

// LoadInstall reads the bootstrap data that waits for a host; nil when there is none.
func LoadInstall(ctx context.Context, c client.Reader, h *v1alpha1.Host) (*Install, error) {
	s := &corev1.Secret{}
	err := c.Get(ctx, client.ObjectKey{Namespace: h.Namespace, Name: InstallSecretName(h.Name)}, s)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the installation of the host %s: %w", h.Name, err)
	}
	in := &Install{read: metav1.Preconditions{UID: &s.UID, ResourceVersion: &s.ResourceVersion}}
	if err := json.Unmarshal(s.Data[installData], in); err != nil {
		return nil, fmt.Errorf("the installation of the host %s is damaged: %w", h.Name, err)
	}
	in.Ignition = s.Data[ignitionData]
	return in, nil
}

// SaveInstall leaves bootstrap data for a host.
func SaveInstall(ctx context.Context, c client.Client, h *v1alpha1.Host, in Install) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return c.Create(ctx, secret(h, InstallSecretName(h.Name), map[string][]byte{installData: b, ignitionData: in.Ignition}))
}

// DeleteInstall removes bootstrap data nobody may have any more. It is fine when there is none.
func DeleteInstall(ctx context.Context, c client.Client, h *v1alpha1.Host) error {
	return client.IgnoreNotFound(c.Delete(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: h.Namespace, Name: InstallSecretName(h.Name)},
	}))
}

// Take removes exactly the data that was read: an error means somebody else took or changed it.
func (in *Install) Take(ctx context.Context, c client.Client, h *v1alpha1.Host) error {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: h.Namespace, Name: InstallSecretName(h.Name)}}
	return c.Delete(ctx, s, client.Preconditions(in.read))
}

func secret(h *v1alpha1.Host, name string, data map[string][]byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: h.Namespace, Name: name,
			Labels: map[string]string{v1alpha1.LabelManaged: v1alpha1.ManagedBy, v1alpha1.LabelRole: "host", LabelHost: h.Name},
			// The Secrets go with the host.
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: v1alpha1.GroupVersion.String(), Kind: "Host", Name: h.Name, UID: h.UID,
			}},
		},
		Type: corev1.SecretTypeOpaque, Data: data,
	}
}
