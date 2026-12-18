package core

import (
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// askAgain asks for a snapshot on a cluster whose restore has ended.
func (b *restoreBench) askAgain(file string) {
	b.t.Helper()
	hc := b.round0()
	hc.Annotations = map[string]string{v1.AnnotationRestoreSnapshot: file}
	if err := b.c.Update(b.t.Context(), hc); err != nil {
		b.t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // the names of a restore come from the second it began in
}

// running are the Jobs of a role that have not ended.
func (b *restoreBench) running(role string) (names []string) {
	for _, j := range b.jobs() {
		if j.Labels[v1.LabelRole] == role && len(j.Status.Conditions) == 0 {
			names = append(names, j.Name)
		}
	}
	return names
}

func (b *restoreBench) end(job string, how batchv1.JobConditionType) {
	b.t.Helper()
	j := &batchv1.Job{}
	if err := b.c.Get(b.t.Context(), client.ObjectKey{Namespace: "cloister-demo", Name: job}, j); err != nil {
		b.t.Fatal(err)
	}
	j.Status.Conditions = []batchv1.JobCondition{{Type: how, Status: corev1.ConditionTrue, Message: "x"}}
	if err := b.c.Status().Update(b.t.Context(), j); err != nil {
		b.t.Fatal(err)
	}
}

// offered says whether a Job offers a snapshot file to the members.
func (b *restoreBench) offered() bool {
	return len(b.running(roleRestoreSource)) > 0
}

// A member's Job keeps trying to fetch the file. Left behind by a restore that failed, it would fetch the file of the
// next one, which has the same address, and write to its member beside the new Job.
func TestAFailedRestoreLeavesNoWriter(t *testing.T) {
	b := newRestoreBench(t, nil)
	b.until(stepWriting, batchv1.JobComplete)
	b.round()
	writers := b.running(roleRestore)
	if len(writers) != 3 {
		t.Fatalf("the Jobs of the members: %v", writers)
	}
	// One member fails for good. The two others have not fetched the file yet.
	b.end(writers[0], batchv1.JobFailed)
	if rec := b.round0().Status.Etcd.Restore; rec.Result != resultFailed || rec.Step != stepWriting {
		t.Fatalf("%+v", rec)
	}
	if left := b.running(roleRestore); len(left) > 0 {
		t.Fatalf("%v are left, and would write under the next restore", left)
	}
	// A pod of theirs that is still going holds the next restore back: nothing is offered to it.
	old := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "old-writer", Namespace: "cloister-demo", Labels: clusterLabels("demo", roleRestore)}}
	if err := b.c.Create(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	b.askAgain(testSnapshot)
	for range 5 {
		b.round()
		b.endJobs(batchv1.JobComplete)
	}
	if rec := b.round0().Status.Etcd.Restore; b.offered() || rec.Step != stepChecking || rec.Message != messageOldWriters {
		t.Fatalf("the file is offered (%v) while a writer of the restore before lives: %+v", b.offered(), rec)
	}
	if err := b.c.Delete(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	if rec := b.until(stepStarting, batchv1.JobComplete); rec.Result != resultRunning {
		t.Errorf("%+v", rec)
	}
}

// A snapshot ends with its rotation, which may remove the very file that is to be restored. The file is checked and
// offered only after that: found missing then, the restore ends before anything is stopped.
func TestTheFileIsOfferedOnlyAfterTheLastSnapshot(t *testing.T) {
	b := newRestoreBench(t, func(hc *v1.HostedCluster, _ *appsv1.StatefulSet) {
		hc.Annotations[v1.AnnotationRestoreSnapshot] += " " + withoutSaving
	})
	scheduled := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: snapshotName("demo") + "-29000000", Namespace: "cloister-demo", Labels: clusterLabels("demo", roleSnapshot)}}
	if err := b.c.Create(t.Context(), scheduled); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		b.round()
	}
	if rec := b.round0().Status.Etcd.Restore; b.offered() || rec.Step != stepChecking || rec.Message != messageSnapshotRuns {
		t.Fatalf("the file is offered (%v) while a snapshot runs: %+v", b.offered(), rec)
	}
	cron := &batchv1.CronJob{}
	if err := b.c.Get(t.Context(), client.ObjectKey{Namespace: "cloister-demo", Name: snapshotName("demo")}, cron); err != nil || cron.Spec.Suspend == nil || !*cron.Spec.Suspend {
		t.Fatalf("the schedule goes on: %v, %+v", err, cron.Spec.Suspend)
	}
	b.end(scheduled.Name, batchv1.JobComplete)
	b.round()
	if rec := b.round0().Status.Etcd.Restore; !b.offered() || !strings.HasPrefix(rec.Message, "Checking") {
		t.Errorf("the file is not offered (%v) after the snapshot has ended: %+v", b.offered(), rec)
	}
}

// The restore before left the cluster stopped, with members that may be half written. One that follows it and ends
// before its own stop must not hand the cluster back to the ordinary steps: they would start those members.
func TestARestoreThatEndsEarlyOnAStoppedClusterLeavesItStopped(t *testing.T) {
	b := newRestoreBench(t, nil)
	b.until(stepWriting, batchv1.JobComplete)
	b.untilFailed(batchv1.JobFailed)
	b.askAgain(testSnapshot)
	// The Job that checks the file fails: the file is damaged.
	rec := b.untilFailed(batchv1.JobFailed)
	if rec.Step != stepStopping || !strings.Contains(rec.Message, "is stopped") || !strings.Contains(rec.Message, "missing or damaged") {
		t.Errorf("%+v", rec)
	}
	_, held, err := b.round()
	if !held || !isSpecError(err) || !scaledDown(b.etcd()) {
		t.Errorf("held %v, %v, etcd stopped %v: the cluster would start with what the first restore left", held, err, scaledDown(b.etcd()))
	}
}
