package bootserver

import (
	"context"
	"maps"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/enrol"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/media"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

// maxWaiting hosts of one boot media may wait for approval. A media in the wrong hands must not fill the API
// server with made-up machines.
const maxWaiting = 100

// proof is how far a machine that enrols can be believed.
type proof struct {
	media *v1alpha1.BootMedia
	// strong: the token of a media that is still valid. An expired media and a start over the network are weak:
	// a machine known already may come back with them, but a person approves it again.
	strong  bool
	expired bool
}

// enrol puts a machine in the inventory, or finds it there, and gives it a credential for this start.
func (s *server) enrol(ctx context.Context, live *settings, q protocol.EnrolRequest) (protocol.EnrolResponse, error) {
	var none protocol.EnrolResponse
	token, err := enrol.Parse(q.Token)
	if err != nil {
		return none, refuse(http.StatusForbidden, err.Error())
	}
	p, err := s.prove(ctx, live, token)
	if err != nil {
		return none, err
	}
	inventory := clean(q.Inventory)
	name, err := hostName(&inventory)
	if err != nil {
		return none, err
	}
	if token.Kind == enrol.KindTicket && !s.tickets.use(token.Nonce, name, s.now()) {
		return none, refuse(http.StatusForbidden, "another machine used this network start already; restart the machine")
	}

	h := &v1alpha1.Host{}
	err = s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: name}, h)
	switch {
	case apierrors.IsNotFound(err):
		if h, err = s.create(ctx, p, name); err != nil {
			return none, err
		}
	case err != nil:
		return none, err
	default:
		if err := s.welcomeBack(ctx, p, h); err != nil {
			return none, err
		}
	}

	secret, hash := enrol.NewCredential()
	if err := hostrecord.Change(ctx, s.Client, h, func(r *hostrecord.Record) { r.CredentialHash = hash }); err != nil {
		return none, err
	}
	err = s.changeStatus(ctx, h, func(h *v1alpha1.Host) {
		h.Status.Inventory = &inventory
		h.Status.BootMedia = p.media.Name
		s.seen(h)
		if hoststate.InstallReason(h) == hoststate.ReasonInstalling {
			hoststate.Failed(h, "The machine restarted in the middle of its installation.")
		}
	})
	if err != nil {
		return none, err
	}
	s.Log.Info("machine enrolled", "host", name, "media", p.media.Name, "kind", token.Kind)
	return protocol.EnrolResponse{Host: name, Credential: secret}, nil
}

// prove checks a token against its BootMedia as it is now.
func (s *server) prove(ctx context.Context, live *settings, token enrol.Token) (proof, error) {
	m := &v1alpha1.BootMedia{}
	err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: token.Media}, m)
	// The same answer for a media that never was and for a wrong token: a stranger learns no names.
	if apierrors.IsNotFound(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) {
		return proof{}, refuse(http.StatusForbidden, enrol.ErrToken.Error())
	}
	if err != nil {
		return proof{}, err
	}
	if err := token.Verify(live.enrolmentKey, string(m.UID), s.now()); err != nil {
		return proof{}, refuse(http.StatusForbidden, err.Error())
	}
	if media.Revoked(m) {
		return proof{}, refuse(http.StatusForbidden, "this boot media was revoked; make a new one")
	}
	expired := !s.now().Before(media.ExpiresAt(m, live.lifetimeHours))
	return proof{media: m, expired: expired, strong: token.Kind == enrol.KindMedia && !expired}, nil
}

func (s *server) create(ctx context.Context, p proof, name string) (*v1alpha1.Host, error) {
	if p.expired {
		return nil, refuse(http.StatusForbidden, "this boot media has expired; make a new one")
	}
	label := client.MatchingLabels{media.LabelBootMedia: p.media.Name}
	list := &v1alpha1.HostList{}
	if err := s.Client.List(ctx, list, client.InNamespace(s.Namespace), label); err != nil {
		return nil, err
	}
	waiting := 0
	for _, h := range list.Items {
		if !h.Spec.Approved {
			waiting++
		}
	}
	if waiting >= maxWaiting {
		return nil, refuse(http.StatusTooManyRequests, "too many machines of this boot media wait for approval; approve or delete some")
	}
	labels := map[string]string{}
	maps.Copy(labels, p.media.Spec.HostLabels)
	maps.Copy(labels, label)
	h := &v1alpha1.Host{
		ObjectMeta: metav1.ObjectMeta{Namespace: s.Namespace, Name: name, Labels: labels},
		Spec:       v1alpha1.HostSpec{Approved: p.strong && p.media.Spec.AutoApprove, ReservedFor: p.media.Spec.ReservedFor},
	}
	return h, s.Client.Create(ctx, h)
}

// welcomeBack decides what a machine that is known already may keep. Its serial numbers are no secret, so they
// prove little: whoever has a media and knows them could pose as the machine while it is off.
func (s *server) welcomeBack(ctx context.Context, p proof, h *v1alpha1.Host) error {
	if !h.DeletionTimestamp.IsZero() {
		return refuse(http.StatusConflict, "this host is being deleted; the machine enrols again in a moment")
	}
	record, err := hostrecord.Load(ctx, s.Client, h)
	if err != nil {
		return err
	}
	// A machine that works now is not replaced. One that restarted waits here for the few minutes until its
	// earlier start counts as gone.
	if record.CredentialHash != "" && !hoststate.Silent(h, s.now()) {
		return refuse(http.StatusConflict, "this machine answered a moment ago from an earlier start; it can enrol again after 3 minutes")
	}
	reason := hoststate.InstallReason(h)
	if reason == hoststate.ReasonWritten {
		return nil // it only gets told to start from its disk
	}
	keeps := p.strong && (reason != hoststate.ReasonClaimed || p.media.Spec.AutoApprove)
	if h.Spec.Approved && !keeps {
		before := h.DeepCopy()
		h.Spec.Approved = false
		if err := s.Client.Patch(ctx, h, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return err
		}
		s.Log.Info("approval withdrawn", "host", h.Name, "media", p.media.Name, "expired", p.expired)
	}
	return nil
}

// changeStatus changes a Host's status on its newest version, with the phase that follows from it.
func (s *server) changeStatus(ctx context.Context, h *v1alpha1.Host, change func(*v1alpha1.Host)) error {
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		if err := s.Client.Get(ctx, client.ObjectKeyFromObject(h), h); err != nil {
			return err
		}
		change(h)
		hoststate.SetPhase(h, s.now())
		return s.Client.Status().Update(ctx, h)
	})
}

func (s *server) seen(h *v1alpha1.Host) {
	now := metav1.NewTime(s.now())
	h.Status.LastSeen = &now
}
