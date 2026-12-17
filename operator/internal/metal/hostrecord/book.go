package hostrecord

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// book is a Secret with one entry for each host. One Secret with a known name, and not one for each host: the boot
// server, which strangers can reach, gets the right to read exactly these by name, and not every Secret beside
// them, such as the passwords of baseboard controllers.
type book string

const (
	// RecordsSecret remembers every host.
	RecordsSecret = "cloister-boot-hosts"
	// InstallsSecret holds the bootstrap data that waits for a machine, for the seconds until it is taken.
	InstallsSecret = "cloister-boot-installs"

	records  = book(RecordsSecret)
	installs = book(InstallsSecret)
)

// patience is for many machines that start at once and write to the same Secret.
var patience = wait.Backoff{Steps: 12, Duration: 10 * time.Millisecond, Factor: 1.6, Jitter: 0.5}

func (b book) read(ctx context.Context, c client.Reader, h *v1alpha1.Host) ([]byte, error) {
	s := &corev1.Secret{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: h.Namespace, Name: string(b)}, s); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read the Secret %s: %w", b, err)
	}
	return s.Data[h.Name], nil
}

// change replaces a host's entry. The write carries the version that was read: of two changes to the same entry the
// second sees the first. A nil entry is removed.
func (b book) change(ctx context.Context, c client.Client, h *v1alpha1.Host, next func(old []byte) ([]byte, error)) error {
	return retry.OnError(patience, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		s := &corev1.Secret{}
		err := c.Get(ctx, client.ObjectKey{Namespace: h.Namespace, Name: string(b)}, s)
		missing := apierrors.IsNotFound(err)
		if err != nil && !missing {
			return fmt.Errorf("read the Secret %s: %w", b, err)
		}
		entry, err := next(s.Data[h.Name])
		if err != nil {
			return err
		}
		if entry == nil {
			if _, there := s.Data[h.Name]; !there {
				return nil
			}
			delete(s.Data, h.Name)
			return c.Update(ctx, s)
		}
		if missing {
			return c.Create(ctx, &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Namespace: h.Namespace, Name: string(b), Labels: map[string]string{
					v1alpha1.LabelManaged: v1alpha1.ManagedBy, v1alpha1.LabelRole: "boot",
				}},
				Type: corev1.SecretTypeOpaque, Data: map[string][]byte{h.Name: entry},
			})
		}
		if s.Data == nil {
			s.Data = map[string][]byte{}
		}
		s.Data[h.Name] = entry
		return c.Update(ctx, s)
	})
}
