package hoststate

import (
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Who may get a machine that ran a node before.
//
// When a pool gives a host back, its old system keeps running, and whoever was root on that node still is. That
// system can read a boot media left in the drive, enrol as the very machine it runs on, and say that it erased its
// disk. Nothing in a report proves otherwise. So a release suspends the approval: the host only serves the cluster
// whose node it ran, whose secrets that system had anyway. For every other cluster somebody outside the machine has
// to vouch for it: a person who powered it off and started it from the media, or Cloister itself when it did the
// same through the baseboard controller.

// AnnotationApprovedFor is on a host whose approval is suspended: the cluster (ClusterKey) that may still have it.
const AnnotationApprovedFor = "cloister.magesgate.com/approved-for"

// ClusterKey names the cluster of a claim.
func ClusterKey(c v1alpha1.HostClaim) string { return c.Namespace + "/" + c.Cluster }

// Used tells whether the machine got a node's data and its disk was not erased since.
func Used(h *v1alpha1.Host) bool {
	return meta.IsStatusConditionFalse(h.Status.Conditions, ConditionClean)
}

// Suspend is the first half of a release, to be written before Release: it ends the approval for every cluster but
// the one that gives the host back. A host that never got a node's data keeps its approval. It tells whether the
// host changed.
func Suspend(h *v1alpha1.Host) bool {
	c := h.Status.ClaimedBy
	if c == nil || !Used(h) || InstallReason(h) == ReasonClaimed {
		return false
	}
	key, kept := ClusterKey(*c), h.Annotations[AnnotationApprovedFor]
	switch {
	case h.Spec.Approved:
		h.Spec.Approved = false
		metav1.SetMetaDataAnnotation(&h.ObjectMeta, AnnotationApprovedFor, key)
	case kept != "" && kept != key:
		delete(h.Annotations, AnnotationApprovedFor)
	default:
		return false
	}
	return true
}

// Doubt is for a machine that ran a node and comes back with nothing but its own word for what it runs now: the
// approval ends, what Suspend left stays. It tells whether the host changed.
func Doubt(h *v1alpha1.Host) bool {
	if h.Status.ClaimedBy != nil || !Used(h) || !h.Spec.Approved {
		return false
	}
	h.Spec.Approved = false
	return true
}

// Withdraw ends the approval for every cluster. It tells whether the host changed.
func Withdraw(h *v1alpha1.Host) bool {
	_, kept := h.Annotations[AnnotationApprovedFor]
	if !h.Spec.Approved && !kept {
		return false
	}
	h.Spec.Approved = false
	delete(h.Annotations, AnnotationApprovedFor)
	return true
}

// Restore gives a suspended approval back, after Cloister itself started the machine from the media. A host that
// nobody had approved stays as it is. It tells whether the host changed.
func Restore(h *v1alpha1.Host) bool {
	if h.Annotations[AnnotationApprovedFor] == "" {
		return false
	}
	h.Spec.Approved = true
	return Settle(h)
}

// Settle forgets the suspension of a host that is approved again. It tells whether the host changed.
func Settle(h *v1alpha1.Host) bool {
	if _, kept := h.Annotations[AnnotationApprovedFor]; !h.Spec.Approved || !kept {
		return false
	}
	delete(h.Annotations, AnnotationApprovedFor)
	return true
}

// MayServe tells whether a cluster (its ClusterKey) may have the host: the one rule for a claim and for giving out
// a node's bootstrap data.
func MayServe(h *v1alpha1.Host, cluster string) bool {
	return h.Spec.Approved || cluster != "" && h.Annotations[AnnotationApprovedFor] == cluster
}

// MayErase tells whether the old node may be erased: somebody approved the host, before its release or after.
func MayErase(h *v1alpha1.Host) bool {
	return h.Spec.Approved || h.Annotations[AnnotationApprovedFor] != ""
}

// howToVouch is what a person has to do before approving a machine that ran a node.
const howToVouch = "Power the machine off, start it from a Cloister boot media, and approve the host only then: " +
	"an old node that still runs can pose as a machine that was erased."
