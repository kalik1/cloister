package metal

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
)

// A pool never takes a machine of the k4all cluster, however far it is, and Cloister never erases one: not after its
// node is gone, and not when an older mark says that its disk holds the node of a pool.
func TestMachineOfTheK4allClusterIsNoPools(t *testing.T) {
	for _, step := range []v1alpha1.K4allStep{
		v1alpha1.K4allAccepted, v1alpha1.K4allFetched, v1alpha1.K4allStarting, v1alpha1.K4allInstalling, v1alpha1.K4allInstalled, v1alpha1.K4allJoined, v1alpha1.K4allFailed,
	} {
		h := freeHost("a", 8, "32Gi", func(h *v1alpha1.Host) {
			h.Status.K4all = &v1alpha1.K4allClaim{Approval: "one", ApprovalUID: "u", Release: "v2.8.6", Step: step, Since: metav1.Now()}
			h.Status.Conditions = []metav1.Condition{{Type: hoststate.ConditionClean, Status: metav1.ConditionFalse, Reason: "OldNode"}}
		})
		if fit, why := pick([]v1alpha1.Host{*h}, v1alpha1.HostClaim{Cluster: "demo"}, parameters{}, time.Now()); len(fit) > 0 || why != "No free machine: 1 in use." {
			t.Errorf("%s: a pool gets it: %q", step, why)
		}
		if hoststate.MustWipe(h) {
			t.Errorf("%s: its disk is to be erased", step)
		}
	}
}
