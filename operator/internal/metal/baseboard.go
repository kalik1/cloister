package metal

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/address"
	"github.com/kalik1/cloister/operator/internal/metal/enrol"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/media"
	"github.com/kalik1/cloister/operator/internal/metal/redfish"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

const (
	// AnnotationPower on a Host asks its baseboard controller for something, once: on, off, reset or boot-media.
	AnnotationPower = "cloister.magesgate.com/power"
	// annotationMediaBoot is when Cloister last started the machine from the media on its own.
	annotationMediaBoot = "cloister.magesgate.com/media-boot"
	// annotationMediaInDrive is on a host from the moment Cloister puts an ISO into its virtual drive until it took
	// the ISO out again.
	annotationMediaInDrive = "cloister.magesgate.com/media-in-drive"

	// Reasons of the condition BMCReady.
	reasonAnswers       = "Answers"
	reasonNoAnswer      = "NoAnswer"
	reasonRequestFailed = "RequestFailed"

	powerOn        = "on"
	powerOff       = "off"
	powerReset     = "reset"
	powerBootMedia = "boot-media"

	// bootAgainAfter gives a slow server the time to start before Cloister resets it once more.
	bootAgainAfter = 30 * time.Minute
	// keepAnswer is how long the failure of a request stays in the status.
	keepAnswer = 10 * time.Minute
	// The controller reads the ISO over the network while the machine runs from it. The start it was made for
	// counts as long.
	isoLifetime = 6 * time.Hour
)

// controller is a machine's baseboard controller.
type controller interface {
	PoweredOn(ctx context.Context) (bool, error)
	On(ctx context.Context) error
	Off(ctx context.Context) error
	Reset(ctx context.Context) error
	// BootISO cuts the power, puts the ISO into the virtual drive and starts the machine from it.
	BootISO(ctx context.Context, iso string) error
	Eject(ctx context.Context) error
}

func dialRedfish(address, user, password string, insecure bool) (controller, error) {
	return redfish.New(address, user, password, insecure)
}

// baseboard reads the power state, does what a person asked for, starts a released machine from the media, and
// takes the media out of an installed one. What goes wrong with a controller is a condition of the host, not an
// error: asking again at once would not help.
func (r *hostReconciler) baseboard(ctx context.Context, h *v1alpha1.Host) error {
	asked := h.Annotations[AnnotationPower]
	stamp := r.now().UTC().Format(time.RFC3339)
	if asked != "" && asked != powerOn && hoststate.K4allKeeps(h) {
		// Cloister's administrators look after hosted clusters. A node of this cluster is not theirs to stop or erase.
		if err := r.annotate(ctx, h, map[string]string{AnnotationPower: ""}); err != nil {
			return err
		}
		setBMC(h, reasonRequestFailed, fmt.Errorf("%s: this machine is a node of the cluster that Cloister runs on, or becomes one, so Cloister does not switch it off; use the pages of its baseboard controller", asked))
		return nil
	}
	if asked != "" {
		// The request goes away first: one that fails half way must not reset a machine again and again.
		change := map[string]string{AnnotationPower: ""}
		if asked == powerBootMedia && h.Spec.BMC != nil {
			change[annotationMediaInDrive] = stamp
		}
		if err := r.annotate(ctx, h, change); err != nil {
			return err
		}
	}
	if h.Spec.BMC == nil {
		h.Status.PoweredOn = nil
		meta.RemoveStatusCondition(&h.Status.Conditions, hoststate.ConditionBMC)
		if asked != "" {
			setBMC(h, reasonRequestFailed, errors.New("this host has no BMC: fill in spec.bmc first"))
		}
		return nil
	}
	bmc, on, err := r.connect(ctx, h)
	h.Status.PoweredOn = on
	if err != nil {
		setBMC(h, reasonNoAnswer, err)
		return nil
	}
	if asked == "" && r.startForWipe(h) {
		if err := r.annotate(ctx, h, map[string]string{annotationMediaBoot: stamp, annotationMediaInDrive: stamp}); err != nil {
			return err
		}
		asked = powerBootMedia
	}
	switch {
	case asked != "":
		if err := r.power(ctx, h, bmc, asked); err != nil {
			setBMC(h, reasonRequestFailed, fmt.Errorf("%s: %w", asked, err))
			return nil
		}
	case h.Annotations[annotationMediaInDrive] != "" && hoststate.NodeOnDisk(h):
		// The node runs from its disk now. What is root on it must find nothing in the drive.
		if err := bmc.Eject(ctx); err != nil {
			setBMC(h, reasonRequestFailed, fmt.Errorf("take the boot media out of the virtual drive: %w", err))
			return nil
		}
		if err := r.annotate(ctx, h, map[string]string{annotationMediaInDrive: ""}); err != nil {
			return err
		}
	default:
		old := meta.FindStatusCondition(h.Status.Conditions, hoststate.ConditionBMC)
		if old != nil && old.Reason == reasonRequestFailed && r.now().Sub(old.LastTransitionTime.Time) < keepAnswer {
			return nil // a person has to be able to read what became of the request
		}
	}
	setBMC(h, reasonAnswers, nil)
	return nil
}

// startForWipe tells whether to start a machine from the media now, to erase the old node. A host that nobody had
// approved is left alone.
func (r *hostReconciler) startForWipe(h *v1alpha1.Host) bool {
	if !hoststate.MustWipe(h) || !hoststate.MayErase(h) || !hoststate.Silent(h, r.now()) || !h.DeletionTimestamp.IsZero() {
		return false
	}
	last, err := time.Parse(time.RFC3339, h.Annotations[annotationMediaBoot])
	return err != nil || r.now().Sub(last) > bootAgainAfter
}

func (r *hostReconciler) power(ctx context.Context, h *v1alpha1.Host, bmc controller, what string) error {
	switch what {
	case powerOn:
		return bmc.On(ctx)
	case powerOff:
		return bmc.Off(ctx)
	case powerReset:
		return bmc.Reset(ctx)
	case powerBootMedia:
		iso, err := r.startISO(ctx, h)
		if err != nil {
			return err
		}
		return bmc.BootISO(ctx, iso)
	}
	return fmt.Errorf("%q is no request Cloister knows: use %s, %s, %s or %s", what, powerOn, powerOff, powerReset, powerBootMedia)
}

// connect reaches the controller and reads whether the machine is on.
func (r *hostReconciler) connect(ctx context.Context, h *v1alpha1.Host) (controller, *bool, error) {
	s := &corev1.Secret{}
	name := h.Spec.BMC.CredentialsSecretName
	err := r.live.Get(ctx, client.ObjectKey{Namespace: h.Namespace, Name: name}, s)
	if apierrors.IsNotFound(err) {
		return nil, nil, fmt.Errorf("the Secret %s with the BMC's username and password does not exist", name)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read the BMC's user name and password: %w", err)
	}
	if len(s.Data["username"]) == 0 || len(s.Data["password"]) == 0 {
		return nil, nil, fmt.Errorf("the Secret %s needs the keys username and password", name)
	}
	bmc, err := r.dial(h.Spec.BMC.Address, string(s.Data["username"]), string(s.Data["password"]), h.Spec.BMC.InsecureSkipVerify)
	if err != nil {
		return nil, nil, err
	}
	on, err := bmc.PoweredOn(ctx)
	if err != nil {
		return nil, nil, err
	}
	return bmc, &on, nil
}

// startISO makes the ISO for one start of this host, and signs the link to it. The ISO is the one of the media the
// host enrolled with, or of another one that is ready for its architecture, but with a token of its own: good for
// this host and for one enrolment. The machine that shows it to the boot server was started by Cloister, from a
// drive nothing else could read, so its word counts where the word of a machine that ran a node does not.
func (r *hostReconciler) startISO(ctx context.Context, h *v1alpha1.Host) (string, error) {
	list := &v1alpha1.BootMediaList{}
	if err := r.client.List(ctx, list, client.InNamespace(h.Namespace)); err != nil {
		return "", err
	}
	lifetime, err := mediaLifetime(ctx, r.client)
	if err != nil {
		return "", err
	}
	var found *v1alpha1.BootMedia
	for i := range list.Items {
		m := &list.Items[i]
		if phase, _ := media.Phase(m, lifetime, r.now()); phase != media.PhaseReady {
			continue
		}
		if h.Status.Inventory != nil && h.Status.Inventory.Architecture != "" && media.GoArchitecture(media.Architecture(m)) != h.Status.Inventory.Architecture {
			continue
		}
		if found == nil || m.Name == h.Status.BootMedia {
			found = m
		}
	}
	if found == nil {
		return "", errors.New("there is no boot media to start this machine from: make one, or wait until it is ready")
	}
	urls, err := address.Resolve(ctx, r.live, r.namespace)
	if err != nil {
		return "", err
	}
	key := &corev1.Secret{}
	if err := r.live.Get(ctx, client.ObjectKey{Namespace: r.namespace, Name: signedurl.SecretName}, key); err != nil {
		return "", fmt.Errorf("the boot server's signing key: %w", err)
	}
	start := hostrecord.Start{Nonce: enrol.NewNonce(), Expires: r.now().Add(isoLifetime)}
	// A start asked for earlier ends here: only the newest ISO counts.
	if err := hostrecord.Change(ctx, r.client, h, func(record *hostrecord.Record) { record.Start = &start }); err != nil {
		return "", fmt.Errorf("note the start of the host %s: %w", h.Name, err)
	}
	return signedurl.StartURL(key.Data[signedurl.SecretKey], urls.HTTPS, found.Name, h.Name, start.Nonce, start.Expires)
}

// annotate changes annotations in one write and keeps the status found so far. An empty value removes one.
func (r *hostReconciler) annotate(ctx context.Context, h *v1alpha1.Host, change map[string]string) error {
	next := h.DeepCopy()
	for key, value := range change {
		if value == "" {
			delete(next.Annotations, key)
		} else {
			metav1.SetMetaDataAnnotation(&next.ObjectMeta, key, value)
		}
	}
	if err := r.client.Patch(ctx, next, client.MergeFromWithOptions(h, client.MergeFromWithOptimisticLock{})); err != nil {
		return err
	}
	h.ObjectMeta = next.ObjectMeta
	return nil
}

func setBMC(h *v1alpha1.Host, reason string, problem error) {
	c := metav1.Condition{Type: hoststate.ConditionBMC, Status: metav1.ConditionTrue, Reason: reason,
		Message: "The BMC answers.", ObservedGeneration: h.Generation}
	if problem != nil {
		c.Status, c.Message = metav1.ConditionFalse, problem.Error()
	}
	meta.SetStatusCondition(&h.Status.Conditions, c)
}
