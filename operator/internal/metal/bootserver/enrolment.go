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
	"github.com/kalik1/cloister/operator/internal/metal/nodeapproval"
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
	// start is the nonce of a token made for one start of this very machine through its baseboard controller. It
	// proves more than any other token, once: the host's record says whether that start is still to come.
	start string
}

// startedFrom is what each token proves about the start of the machine that shows it.
var startedFrom = map[enrol.Kind]v1alpha1.HostStartedFrom{
	enrol.KindMedia:  v1alpha1.StartedFromMedia,
	enrol.KindTicket: v1alpha1.StartedFromNetwork,
	enrol.KindStart:  v1alpha1.StartedFromBaseboard,
}

// startOver answers a token of one start that does not count: used already, replaced by a newer start, too old, or
// made for another machine. Like a used start over the network it is refused, not taken for less.
var startOver = refuse(http.StatusForbidden, "this boot media was made for one start of one machine, and that start is over; ask Cloister to start the machine from the media again")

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

	own := token.Kind == enrol.KindStart
	if own {
		if token.Host != name || token.Nonce == "" {
			return none, startOver
		}
		p.start = token.Nonce
	}

	h := &v1alpha1.Host{}
	installed := false
	err = s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: name}, h)
	switch {
	case apierrors.IsNotFound(err) && own:
		return none, startOver // the host was deleted since
	case apierrors.IsNotFound(err):
		if h, err = s.create(ctx, p, name); err != nil {
			return none, err
		}
	case err != nil:
		return none, err
	default:
		if installed, err = s.welcomeBack(ctx, p, h); err != nil {
			return none, err
		}
	}

	secret, hash := enrol.NewCredential()
	lost := false
	err = hostrecord.Change(ctx, s.Client, h, func(r *hostrecord.Record) {
		// Checked again in the write that makes the credential: a start that was replaced or ended since counts
		// for nothing. It ends with the first request that uses the credential (endStart).
		if lost = own && !r.Start.Is(p.start, s.now()); lost {
			return
		}
		if own {
			r.Start.Enrolled = true
		}
		r.CredentialHash, r.DiskOnly = hash, installed
		if !installed {
			r.Media, r.MediaUID, r.StartedFrom, r.Installer = p.media.Name, p.media.UID, startedFrom[token.Kind], nil
		}
	})
	if err != nil {
		return none, err
	}
	if lost {
		return none, startOver
	}
	if installed {
		// The host of a node stays as it is: its addresses are the node's, whatever this machine says of itself.
		s.Log.Info("an installed machine started from the media; it is sent on to its disk", "host", name, "media", p.media.Name, "kind", token.Kind)
		return protocol.EnrolResponse{Host: name, Credential: secret}, nil
	}
	err = s.changeStatus(ctx, h, func(h *v1alpha1.Host) {
		h.Status.Inventory = &inventory
		h.Status.BootMedia = p.media.Name
		h.Status.Start = nodeapproval.StartName(hash)
		h.Status.StartedFrom = startedFrom[token.Kind]
		// An approval for the k4all cluster is for one start of the machine: a person looks at this one again.
		hoststate.StartOver(h)
		s.seen(h)
		if hoststate.InstallReason(h) == hoststate.ReasonInstalling {
			hoststate.Failed(h, "The machine restarted in the middle of its installation.")
		}
	})
	if err != nil {
		return none, err
	}
	s.Log.Info("machine enrolled", "host", name, "media", p.media.Name, "kind", token.Kind, "startedByCloister", own)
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
// prove little: whoever has a media and knows them could pose as the machine while it is off. And a machine that
// ran a node may still run it: what it says about itself proves nothing. Only a start that Cloister made itself
// through the baseboard controller needs no person.
//
// installed tells that the machine has its node on the disk. A running node is silent here, so anybody with a token
// and its serial numbers can enrol in its place: what they get is good for hearing "start from your disk", which is
// all a node that started from the media by mistake needs, and changes nothing on the host.
func (s *server) welcomeBack(ctx context.Context, p proof, h *v1alpha1.Host) (installed bool, err error) {
	if !h.DeletionTimestamp.IsZero() {
		return false, refuse(http.StatusConflict, "this host is being deleted; the machine enrols again in a moment")
	}
	record, err := hostrecord.Load(ctx, s.Client, h)
	if err != nil {
		return false, err
	}
	own := p.start != ""
	if own && (p.expired || !record.Start.Is(p.start, s.now())) {
		return false, startOver
	}
	// A machine that works now is not replaced. One that restarted waits here for the few minutes until its
	// earlier start counts as gone. Not after a start by Cloister: it cut the power, so the earlier start is gone.
	if !own && record.CredentialHash != "" && !record.DiskOnly && !hoststate.Silent(h, s.now()) {
		return false, refuse(http.StatusConflict, "this machine answered a moment ago from an earlier start; it can enrol again after 3 minutes")
	}
	reason := hoststate.InstallReason(h)
	if hoststate.NodeOnDisk(h) {
		return true, nil
	}
	if h.Status.K4all != nil {
		if joined, err := s.startOfK4all(ctx, h); joined || err != nil {
			return joined, err
		}
	}
	before, changed := h.DeepCopy(), false
	switch {
	case own:
		changed = hoststate.Restore(h)
	case !p.strong || (reason == hoststate.ReasonClaimed && !p.media.Spec.AutoApprove):
		changed = hoststate.Withdraw(h)
	default:
		changed = hoststate.Doubt(h)
	}
	if changed {
		if err := s.Client.Patch(ctx, h, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			if apierrors.IsConflict(err) {
				return false, refuse(http.StatusConflict, "the host changed a moment ago; the machine enrols again in a moment")
			}
			return false, err
		}
		s.Log.Info("approval changed", "host", h.Name, "media", p.media.Name, "approved", h.Spec.Approved,
			"onlyFor", h.Annotations[hoststate.AnnotationApprovedFor], "expired", p.expired, "startedByCloister", own)
	}
	return false, nil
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
