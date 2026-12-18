package core

import (
	"fmt"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// etcdPods makes the pods of the bench's etcd, one for every word: "ready", "down" (not ready), "going" (ready, and
// being removed) or "gone" (no pod).
func (b *restoreBench) etcdPods(states ...string) {
	b.t.Helper()
	for i, state := range states {
		if state == "gone" {
			continue
		}
		p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("demo-etcd-%d", i), Namespace: "cloister-demo", Labels: clusterLabels("demo", roleEtcd)}}
		if state == "going" {
			p.Finalizers = []string{"cloister.magesgate.com/test"}
		}
		if err := b.c.Create(b.t.Context(), p); err != nil {
			b.t.Fatal(err)
		}
		ready := corev1.ConditionTrue
		if state == "down" {
			ready = corev1.ConditionFalse
		}
		p.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: ready}}
		if err := b.c.Status().Update(b.t.Context(), p); err != nil {
			b.t.Fatal(err)
		}
		if state == "going" {
			if err := b.c.Delete(b.t.Context(), p); err != nil {
				b.t.Fatal(err)
			}
		}
	}
}

func TestSnapshotMember(t *testing.T) {
	for name, c := range map[string]struct {
		pods []string
		want int
	}{
		"all serve":                     {[]string{"ready", "ready", "ready"}, 0},
		"the first is down":             {[]string{"down", "ready", "ready"}, 1},
		"the first has no pod":          {[]string{"gone", "ready", "ready"}, 1},
		"the first is on its way out":   {[]string{"going", "down", "ready"}, 2},
		"none serves":                   {[]string{"down", "down", "gone"}, 0},
		"no pod at all":                 {nil, 0},
		"a pod of an old fourth member": {[]string{"down", "down", "down", "ready"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			b := newRestoreBench(t, nil)
			b.etcdPods(c.pods...)
			hc := b.round0()
			got, err := (&clusterRun{ClusterReconciler: b.r, hc: hc, cfg: &v1.CloisterConfig{}}).snapshotMember(t.Context())
			if err != nil || got != c.want {
				t.Errorf("member %d, %v", got, err)
			}
		})
	}
}

// etcd serves with two members of three, and a restore is taken then. Saving the present state must not depend on
// the member that is down: the only way on would be to give that state up.
func TestSavingAsksAMemberThatServes(t *testing.T) {
	b := newRestoreBench(t, func(_ *v1.HostedCluster, etcd *appsv1.StatefulSet) { etcd.Status.ReadyReplicas = 2 })
	b.etcdPods("down", "ready", "ready")
	b.until(stepSaving, batchv1.JobComplete)
	// The request goes, the schedule stops, the Job starts: a round each.
	for range 3 {
		b.round()
	}
	var asked string
	for _, j := range b.jobs() {
		if !strings.HasSuffix(j.Name, "-save") {
			continue
		}
		for _, arg := range j.Spec.Template.Spec.InitContainers[0].Command {
			if value, found := strings.CutPrefix(arg, "--endpoints="); found {
				asked = value
			}
		}
	}
	if want := "https://" + etcdMemberHost("demo", 1) + ":2379"; asked != want {
		t.Errorf("the present state is asked of %q, and the member that serves is %s", asked, want)
	}
}
