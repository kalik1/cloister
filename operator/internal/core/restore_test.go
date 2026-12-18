package core

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

const testSnapshot = "etcd-20261217T154402Z.db"

func TestParseRestore(t *testing.T) {
	for value, want := range map[string]struct {
		lose, ok bool
	}{
		testSnapshot: {false, true}, testSnapshot + " without-saving": {true, true}, "before-restore-20261217T154402Z.db": {false, true},
		"": {}, testSnapshot + " please": {}, "../../etc/passwd": {}, ".partial-x.db": {}, testSnapshot + "\n--data-dir=/": {}, "x" + testSnapshot: {},
	} {
		_, lose, err := parseRestore(value)
		if (err == nil) != want.ok || lose != want.lose {
			t.Errorf("%q: lose %v, %v", value, lose, err)
		}
	}
}

func TestParseSnapshotList(t *testing.T) {
	got := parseSnapshotList("etcd-20261217T154218Z.db 6094880\nbefore-restore-20261217T160000Z.db 7\nlost+found 4096\netcd-20261217T154402Z.db 6094881\nnonsense\n")
	if len(got) != 3 || got[0].Name != "before-restore-20261217T160000Z.db" || got[1].Name != testSnapshot || got[1].SizeBytes != 6094881 || got[2].Time.Minute() != 42 {
		t.Errorf("%+v", got)
	}
}

// restoreBench is a cluster of three members with one snapshot, and the rounds of its controller.
type restoreBench struct {
	t   *testing.T
	c   client.Client
	rec *events.FakeRecorder
	r   *ClusterReconciler
}

func newRestoreBench(t *testing.T, change func(*v1.HostedCluster, *appsv1.StatefulSet)) *restoreBench {
	hc := testCluster()
	hc.Spec.Etcd.Snapshots = v1.SnapshotSpec{Enabled: true, Keep: 2}
	hc.Status.Etcd.Snapshots = []v1.SnapshotFile{{Name: testSnapshot}}
	hc.Annotations = map[string]string{v1.AnnotationRestoreSnapshot: testSnapshot}
	etcd := etcdStatefulSet(hc, "3.6.8-0", "", &appsv1.StatefulSet{})
	etcd.Status = appsv1.StatefulSetStatus{Replicas: 3, ReadyReplicas: 3}
	if change != nil {
		change(hc, etcd)
	}
	tcp := newObject(gvkTenantControlPlane, "cloister-demo", "demo-cp")
	tcp.Object["spec"] = map[string]any{"controlPlane": map[string]any{"deployment": map[string]any{"replicas": int64(2)}}}
	c := testClient(t, hc, etcd, tcp, newObject(gvkCluster, "cloister-demo", "demo"),
		&corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: snapshotName("demo"), Namespace: "cloister-demo"}},
		&batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: snapshotName("demo"), Namespace: "cloister-demo"}},
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "demo-cp", Namespace: "cloister-demo"}, Spec: appsv1.DeploymentSpec{Replicas: ptrTo(int32(0))}})
	rec := testEvents()
	return &restoreBench{t: t, c: c, rec: rec, r: &ClusterReconciler{Client: c, Events: rec}}
}

// round does what Reconcile does around restore.
func (b *restoreBench) round() (hc *v1.HostedCluster, held bool, err error) {
	b.t.Helper()
	hc = &v1.HostedCluster{}
	if err := b.c.Get(b.t.Context(), client.ObjectKey{Name: "demo"}, hc); err != nil {
		b.t.Fatal(err)
	}
	run := &clusterRun{ClusterReconciler: b.r, hc: hc, cfg: &v1.CloisterConfig{}}
	held, err = run.restore(b.t.Context())
	if uerr := b.c.Status().Update(b.t.Context(), hc); uerr != nil {
		b.t.Fatal(uerr)
	}
	run.tell()
	return hc, held, err
}

// until repeats rounds up to a step, and ends every Job with the given condition meanwhile.
func (b *restoreBench) until(step string, end batchv1.JobConditionType) *v1.RestoreRecord {
	b.t.Helper()
	for range 20 {
		hc, _, err := b.round()
		if rec := hc.Status.Etcd.Restore; rec != nil && rec.Step == step {
			return rec
		}
		if err != nil && !isSpecError(err) {
			b.t.Fatal(err)
		}
		b.endJobs(end)
		etcd := b.etcd()
		if scaledDown(etcd) && etcd.Status.Replicas > 0 {
			etcd.Status = appsv1.StatefulSetStatus{}
			if err := b.c.Status().Update(b.t.Context(), etcd); err != nil {
				b.t.Fatal(err)
			}
		}
	}
	b.t.Fatalf("never reached %q", step)
	return nil
}

func (b *restoreBench) jobs() []batchv1.Job {
	l := &batchv1.JobList{}
	if err := b.c.List(b.t.Context(), l); err != nil {
		b.t.Fatal(err)
	}
	return l.Items
}

func (b *restoreBench) endJobs(how batchv1.JobConditionType) {
	for _, j := range b.jobs() {
		if strings.HasSuffix(j.Name, "-source") && how == batchv1.JobComplete {
			j.Status.Ready = ptrTo(int32(1))
		} else if len(j.Status.Conditions) == 0 {
			j.Status.Conditions = []batchv1.JobCondition{{Type: how, Status: corev1.ConditionTrue, Message: "x"}}
		}
		if err := b.c.Status().Update(b.t.Context(), &j); err != nil {
			b.t.Fatal(err)
		}
	}
}

func (b *restoreBench) etcd() *appsv1.StatefulSet {
	s := &appsv1.StatefulSet{}
	if err := b.c.Get(b.t.Context(), client.ObjectKey{Namespace: "cloister-demo", Name: "demo-etcd"}, s); err != nil {
		b.t.Fatal(err)
	}
	return s
}

func TestRestoreStopsTheClusterOnlyAfterTheCheck(t *testing.T) {
	b := newRestoreBench(t, nil)
	b.until(stepSaving, batchv1.JobComplete)
	if len(b.jobs()) > 0 {
		t.Error("it acted before the request was recorded")
	}
	b.until(stepChecking, batchv1.JobComplete)
	b.until(stepStopping, batchv1.JobComplete)
	if scaledDown(b.etcd()) {
		t.Error("etcd was stopped before the snapshot was checked")
	}
	b.until(stepWriting, batchv1.JobComplete)
	if e := b.etcd(); !scaledDown(e) || etcdMembers(e) != 3 {
		t.Errorf("etcd has %d replicas and %d members", *e.Spec.Replicas, etcdMembers(e))
	}
	b.until(stepStarting, batchv1.JobComplete)
	hc, held, err := b.round()
	if held || err != nil || hc.Annotations[v1.AnnotationRestoreSnapshot] != "" {
		t.Errorf("held %v, %v, annotations %v: the ordinary steps must start the cluster", held, err, hc.Annotations)
	}
	members, bumps := 0, map[string]bool{}
	for _, j := range b.jobs() {
		if j.Labels[v1.LabelRole] != roleRestore {
			continue
		}
		members++
		for _, arg := range j.Spec.Template.Spec.Containers[0].Command {
			if strings.HasPrefix(arg, "--bump-revision=") {
				bumps[arg] = true
			}
		}
	}
	if members != 3 || len(bumps) != 1 {
		t.Errorf("%d members were written, with the revisions %v: all need the same", members, bumps)
	}
}

func TestRestoreFails(t *testing.T) {
	t.Run("while saving: the cluster goes on", func(t *testing.T) {
		b := newRestoreBench(t, nil)
		b.until("", batchv1.JobFailed)
		hc, held, err := b.round()
		if rec := hc.Status.Etcd.Restore; held || err != nil || rec.Result != resultFailed || scaledDown(b.etcd()) {
			t.Errorf("held %v, %v, %+v", held, err, rec)
		}
	})
	t.Run("while writing: the cluster stays stopped", func(t *testing.T) {
		b := newRestoreBench(t, nil)
		b.until(stepWriting, batchv1.JobComplete)
		b.until("", batchv1.JobFailed)
		hc, held, err := b.round()
		if !held || !isSpecError(err) || !strings.Contains(err.Error(), "is stopped") {
			t.Fatalf("held %v, %v", held, err)
		}
		// Asked again, it must not try to save what is no longer there.
		hc.Annotations = map[string]string{v1.AnnotationRestoreSnapshot: testSnapshot}
		if err := b.c.Update(t.Context(), hc); err != nil {
			t.Fatal(err)
		}
		if hc, _, _ = b.round(); hc.Status.Etcd.Restore.Step != stepChecking {
			t.Errorf("%+v", hc.Status.Etcd.Restore)
		}
	})
}

func TestMain(m *testing.M) {
	// The rounds below are those of three members; what people get is in TestRestoreNeedsOneMember.
	restoreManyMembers = true
	os.Exit(m.Run())
}

func TestRestoreNeedsOneMember(t *testing.T) {
	restoreManyMembers = false
	defer func() { restoreManyMembers = true }()
	b := newRestoreBench(t, nil)
	hc, _, err := b.round()
	if err != nil || hc.Status.Etcd.Restore != nil || len(hc.Annotations) > 0 {
		t.Errorf("%v, %+v, %v", err, hc.Status.Etcd.Restore, hc.Annotations)
	}
	if got := <-b.rec.Events; !strings.Contains(got, "RestoreRefused") || !strings.Contains(got, "one member") {
		t.Errorf("event %q", got)
	}
}

func TestRestoreIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*v1.HostedCluster, *appsv1.StatefulSet)
		want   string
	}{
		"unknown file": {func(h *v1.HostedCluster, _ *appsv1.StatefulSet) {
			h.Annotations[v1.AnnotationRestoreSnapshot] = "etcd-20200101T000000Z.db"
		}, "has no snapshot"},
		"paused":       {func(h *v1.HostedCluster, _ *appsv1.StatefulSet) { h.Spec.Paused = true }, "paused"},
		"etcd is down": {func(_ *v1.HostedCluster, s *appsv1.StatefulSet) { s.Status.ReadyReplicas = 1 }, "without-saving"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newRestoreBench(t, c.change)
			hc, _, err := b.round()
			if err != nil || hc.Status.Etcd.Restore != nil || len(hc.Annotations) > 0 {
				t.Errorf("%v, %+v, %v", err, hc.Status.Etcd.Restore, hc.Annotations)
			}
			if got := <-b.rec.Events; !strings.Contains(got, "RestoreRefused") || !strings.Contains(got, c.want) {
				t.Errorf("event %q", got)
			}
		})
	}
	b := newRestoreBench(t, func(h *v1.HostedCluster, s *appsv1.StatefulSet) {
		s.Status.ReadyReplicas = 0
		h.Annotations[v1.AnnotationRestoreSnapshot] += " without-saving"
	})
	if rec := b.until(stepChecking, batchv1.JobComplete); !rec.WithoutSaving {
		t.Errorf("%+v", rec)
	}
}

func TestRevisionsOnlyGrow(t *testing.T) {
	first := &v1.RestoreRecord{StartedAt: metav1.Now()}
	second := &v1.RestoreRecord{StartedAt: metav1.NewTime(first.StartedAt.Add(time.Minute))}
	if len(revisionBump(first)) != len(revisionBump(second)) || revisionBump(first) >= revisionBump(second) {
		t.Errorf("%s then %s", revisionBump(first), revisionBump(second))
	}
}

func TestCompareNodes(t *testing.T) {
	machine := func(name, node string) unstructured.Unstructured {
		m := testMachine(name, "workers")
		if node != "" {
			m.Object["status"] = map[string]any{"nodeRef": map[string]any{"name": node}}
		}
		return *m
	}
	node := func(name, machine, ns string) corev1.Node {
		n := corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}}
		if machine != "" {
			n.Annotations = map[string]string{annotationNodeMachine: machine, annotationNodeNamespace: ns}
		}
		return n
	}
	lost, ghosts := compareNodes("cloister-demo",
		[]unstructured.Unstructured{machine("m1", "n1"), machine("later", "n2"), machine("joining", "")},
		[]corev1.Node{node("n1", "m1", "cloister-demo"), node("gone", "m0", "cloister-demo"), node("by-hand", "", ""), node("other", "m9", "elsewhere")})
	if len(lost) != 1 || lost[0].GetName() != "later" || len(ghosts) != 1 || ghosts[0].Name != "gone" {
		t.Errorf("lost %v, ghosts %v", lost, ghosts)
	}
}

func TestNamesFit(t *testing.T) {
	cluster := strings.Repeat("x", 40)
	rec := &v1.RestoreRecord{StartedAt: metav1.Now()}
	if n := len(snapshotName(cluster)); n > 52 {
		t.Errorf("the CronJob's name has %d characters, 52 are allowed", n)
	}
	if n := len(restoreName(cluster, rec) + "-source"); n > 63 {
		t.Errorf("a Job's name has %d characters, 63 are allowed", n)
	}
}

func TestRestoringHidesOtherStates(t *testing.T) {
	st := v1.HostedClusterStatus{Version: "v1.36.8"}
	st.Etcd.Restore = &v1.RestoreRecord{Result: resultRunning, Message: "m"}
	hc := testCluster()
	hc.Status = st
	if got, _ := clusterPhase(hc, nil, errors.New("x")); got != v1.ClusterRestoring {
		t.Errorf("%s", got)
	}
}
