package hoststate

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Without a boot server nobody hears the machine. The installation still ends one day, and a node never does.
func TestInstallationThatNobodyHears(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for step, ends := range map[v1alpha1.K4allStep]bool{
		v1alpha1.K4allAccepted: false, v1alpha1.K4allFetched: true, v1alpha1.K4allStarting: true, v1alpha1.K4allInstalling: true,
		v1alpha1.K4allInstalled: false, v1alpha1.K4allJoined: false, v1alpha1.K4allFailed: false,
	} {
		h, seen := &v1alpha1.Host{}, metav1.NewTime(now)
		TakeForK4all(h, "one", "u", "v2.8.6", now.Add(-24*time.Hour))
		h.Status.K4all.Step, h.Status.LastSeen = step, &seen
		if StopUnheardK4all(h, now.Add(UnheardWithin)) {
			t.Errorf("%s: ended too early", step)
		}
		if got := StopUnheardK4all(h, now.Add(UnheardWithin+time.Second)); got != ends || ends != (K4allStep(h) == v1alpha1.K4allFailed) && step != v1alpha1.K4allFailed {
			t.Errorf("%s: ended %v, the step is %s", step, got, K4allStep(h))
		}
	}
}
