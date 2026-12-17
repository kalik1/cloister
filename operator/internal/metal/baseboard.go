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
	// The controller reads the ISO over the network while the machine runs from it.
	isoLifetime = 6 * time.Hour
)

// controller is a machine's baseboard controller.
type controller interface {
	PoweredOn(ctx context.Context) (bool, error)
	On(ctx context.Context) error
	Off(ctx context.Context) error
	Reset(ctx context.Context) error
	BootISO(ctx context.Context, iso string) error
}

func dialRedfish(address, user, password string, insecure bool) (controller, error) {
	return redfish.New(address, user, password, insecure)
}

// baseboard reads the power state, does what a person asked for, and starts a released machine from the media. What
// goes wrong with a controller is a condition of the host, not an error: asking again at once would not help.
func (r *hostReconciler) baseboard(ctx context.Context, h *v1alpha1.Host) error {
	asked := h.Annotations[AnnotationPower]
	if asked != "" {
		// The request goes away first: one that fails half way must not reset a machine again and again.
		if err := r.annotate(ctx, h, AnnotationPower, ""); err != nil {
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
		if err := r.annotate(ctx, h, annotationMediaBoot, r.now().UTC().Format(time.RFC3339)); err != nil {
			return err
		}
		asked = powerBootMedia
	}
	if asked != "" {
		if err := r.power(ctx, h, bmc, asked); err != nil {
			setBMC(h, reasonRequestFailed, fmt.Errorf("%s: %w", asked, err))
			return nil
		}
	} else if old := meta.FindStatusCondition(h.Status.Conditions, hoststate.ConditionBMC); old != nil &&
		old.Reason == reasonRequestFailed && r.now().Sub(old.LastTransitionTime.Time) < keepAnswer {
		return nil // a person has to be able to read what became of the request
	}
	setBMC(h, reasonAnswers, nil)
	return nil
}

// startForWipe tells whether to start a machine from the media now, to erase the old node.
func (r *hostReconciler) startForWipe(h *v1alpha1.Host) bool {
	if !hoststate.MustWipe(h) || !h.Spec.Approved || !hoststate.Silent(h, r.now()) || !h.DeletionTimestamp.IsZero() {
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
		iso, err := r.mediaURL(ctx, h)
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

// mediaURL signs a link to the ISO of the media the host enrolled with, or of another one that is ready for its
// architecture.
func (r *hostReconciler) mediaURL(ctx context.Context, h *v1alpha1.Host) (string, error) {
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
	return signedurl.ISOURL(key.Data[signedurl.SecretKey], urls.HTTPS, found.Name, r.now().Add(isoLifetime))
}

// annotate changes one annotation and keeps the status found so far. An empty value removes it.
func (r *hostReconciler) annotate(ctx context.Context, h *v1alpha1.Host, key, value string) error {
	next := h.DeepCopy()
	if value == "" {
		delete(next.Annotations, key)
	} else {
		metav1.SetMetaDataAnnotation(&next.ObjectMeta, key, value)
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
