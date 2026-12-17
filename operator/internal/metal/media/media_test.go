package media

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func TestPhase(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	made := func(ago time.Duration, change func(*v1alpha1.BootMedia)) *v1alpha1.BootMedia {
		m := &v1alpha1.BootMedia{ObjectMeta: metav1.ObjectMeta{CreationTimestamp: metav1.NewTime(now.Add(-ago))}}
		m.Status.Conditions = []metav1.Condition{{Type: ConditionImageReady, Status: metav1.ConditionTrue, Reason: ReasonReady}}
		if change != nil {
			change(m)
		}
		return m
	}
	image := func(reason string) func(*v1alpha1.BootMedia) {
		return func(m *v1alpha1.BootMedia) {
			m.Status.Conditions[0] = metav1.Condition{Type: ConditionImageReady, Status: metav1.ConditionFalse, Reason: reason, Message: "x"}
		}
	}
	for name, c := range map[string]struct {
		media *v1alpha1.BootMedia
		want  string
	}{
		"ready":             {made(time.Hour, nil), PhaseReady},
		"older than a week": {made(169*time.Hour, nil), PhaseExpired},
		"its own end": {made(time.Hour, func(m *v1alpha1.BootMedia) {
			m.Spec.ExpiresAt = &metav1.Time{Time: now.Add(-time.Second)}
		}), PhaseExpired},
		"revoked wins":    {made(169*time.Hour, func(m *v1alpha1.BootMedia) { m.Spec.Revoked = true }), PhaseRevoked},
		"no server yet":   {made(0, func(m *v1alpha1.BootMedia) { m.Status.Conditions = nil }), PhasePreparing},
		"downloading":     {made(0, image(ReasonDownloading)), PhasePreparing},
		"download failed": {made(0, image(ReasonDownloadFailed)), PhaseFailed},
	} {
		t.Run(name, func(t *testing.T) {
			got, message := Phase(c.media, 0, now)
			if got != c.want || message == "" {
				t.Errorf("got %s (%s), want %s", got, message, c.want)
			}
		})
	}
}
