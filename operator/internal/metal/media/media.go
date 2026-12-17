// Package media decides whether a BootMedia may be downloaded and used. The controller shows it; the boot server
// asks again at every use, from the object itself, so that a revoked media stops at once.
package media

import (
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

const (
	// ConditionImageReady: the boot server has the base image and the agent for the media's architecture.
	ConditionImageReady = "ImageReady"
	// ReasonDownloading and the others explain ConditionImageReady.
	ReasonDownloading    = "Downloading"
	ReasonDownloadFailed = "DownloadFailed"
	ReasonNoAgent        = "NoAgent"
	ReasonInvalid        = "InvalidMedia"
	ReasonReady          = "Ready"

	// Phases of a BootMedia.
	PhasePreparing = "Preparing"
	PhaseReady     = "Ready"
	PhaseExpired   = "Expired"
	PhaseRevoked   = "Revoked"
	PhaseFailed    = "Failed"

	// DefaultLifetimeHours when the CloisterConfig says nothing.
	DefaultLifetimeHours = 168

	// LabelBootMedia on a Host names the media it enrolled with first.
	LabelBootMedia = "cloister.magesgate.com/boot-media"
)

// ExpiresAt is when new machines stop being able to enrol.
func ExpiresAt(m *v1alpha1.BootMedia, lifetimeHours int32) time.Time {
	if m.Spec.ExpiresAt != nil {
		return m.Spec.ExpiresAt.Time
	}
	if lifetimeHours <= 0 {
		lifetimeHours = DefaultLifetimeHours
	}
	return m.CreationTimestamp.Add(time.Duration(lifetimeHours) * time.Hour)
}

// Revoked tells whether the media must not work for anybody, not even for a machine it enrolled before.
func Revoked(m *v1alpha1.BootMedia) bool { return m.Spec.Revoked || !m.DeletionTimestamp.IsZero() }

// Phase is the media's state in one word, with a sentence for people.
func Phase(m *v1alpha1.BootMedia, lifetimeHours int32, now time.Time) (string, string) {
	ends := ExpiresAt(m, lifetimeHours)
	ready := meta.FindStatusCondition(m.Status.Conditions, ConditionImageReady)
	switch {
	case Revoked(m):
		return PhaseRevoked, "Revoked: no machine can start with it any more."
	case !now.Before(ends):
		return PhaseExpired, "Expired: new machines cannot enrol with it. Make a new boot media."
	case ready == nil:
		return PhasePreparing, "Waiting for the boot server."
	case ready.Status == metav1.ConditionTrue:
		return PhaseReady, fmt.Sprintf("Ready to download. Machines can enrol until %s.", ends.UTC().Format("2006-01-02 15:04 MST"))
	case ready.Reason == ReasonDownloading:
		return PhasePreparing, ready.Message
	}
	return PhaseFailed, ready.Message
}

// Architecture is the media's, in Fedora's spelling.
func Architecture(m *v1alpha1.BootMedia) string {
	if m.Spec.Architecture == "" {
		return "x86_64"
	}
	return m.Spec.Architecture
}

// GoArchitecture is an architecture in the spelling of Kubernetes and of the agent's file name.
func GoArchitecture(fedora string) string {
	if fedora == "aarch64" {
		return "arm64"
	}
	return "amd64"
}
