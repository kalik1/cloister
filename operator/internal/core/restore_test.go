package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	// hashes is what the members answer after they were written.
	hashes string
}

const testSum = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

// answer is what etcdctl writes for members with these hashes, all at revision 7.
func answer(hashes ...int) string {
	var out []string
	for i, h := range hashes {
		out = append(out, fmt.Sprintf(`{"Endpoint":"https://m%d:2379","HashKV":{"header":{"cluster_id":1,"member_id":%d,"revision":7,"raft_term":2},"hash":%d,"compact_revision":7,"hash_revision":7}}`, i, 100+i, h))
	}
	return "[" + strings.Join(out, ",") + "]\n"
}

func (b *restoreBench) Log(context.Context, string, string, string) (string, error) {
	return b.hashes, nil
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
	b := &restoreBench{t: t, c: c, rec: testEvents(), hashes: answer(5, 5, 5)}
	b.r = &ClusterReconciler{Client: c, Events: b.rec, Logs: b, Options: Options{Image: "cloister:test", SystemNamespace: "cloister-system"}}
	return b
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

func (b *restoreBench) round0() *v1.HostedCluster {
	hc, _, _ := b.round()
	return hc
}

// until repeats rounds up to a step, and ends every Job with the given condition meanwhile.
func (b *restoreBench) until(step string, end batchv1.JobConditionType) *v1.RestoreRecord {
	b.t.Helper()
	return b.rounds(end, "the step "+step, func(rec *v1.RestoreRecord) bool { return rec.Result == resultRunning && rec.Step == step })
}

// untilFailed repeats rounds until the restore has failed.
func (b *restoreBench) untilFailed(end batchv1.JobConditionType) *v1.RestoreRecord {
	b.t.Helper()
	return b.rounds(end, "a failure", func(rec *v1.RestoreRecord) bool { return rec.Result == resultFailed })
}

func (b *restoreBench) rounds(end batchv1.JobConditionType, what string, there func(*v1.RestoreRecord) bool) *v1.RestoreRecord {
	b.t.Helper()
	for range 20 {
		hc, _, err := b.round()
		if rec := hc.Status.Etcd.Restore; rec != nil && there(rec) {
			return rec
		}
		if err != nil && !isSpecError(err) {
			b.t.Fatal(err)
		}
		b.endJobs(end)
		b.moveEtcd()
	}
	b.t.Fatalf("never reached %s", what)
	return nil
}

func (b *restoreBench) jobs() []batchv1.Job {
	l := &batchv1.JobList{}
	if err := b.c.List(b.t.Context(), l); err != nil {
		b.t.Fatal(err)
	}
	return l.Items
}

// moveEtcd lets the pods of etcd follow the number that was asked for.
func (b *restoreBench) moveEtcd() {
	etcd := b.etcd()
	if want := *etcd.Spec.Replicas; etcd.Status.Replicas != want {
		etcd.Status = appsv1.StatefulSetStatus{Replicas: want, ReadyReplicas: want}
		if err := b.c.Status().Update(b.t.Context(), etcd); err != nil {
			b.t.Fatal(err)
		}
	}
}

// endJobs does what the Job controller and the kubelet do: the source comes up with the checksum of the file, every
// other Job ends, with a pod that has succeeded.
func (b *restoreBench) endJobs(how batchv1.JobConditionType) {
	for _, j := range b.jobs() {
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: j.Name, Namespace: j.Namespace, Labels: map[string]string{batchv1.JobNameLabel: j.Name}}}
		if strings.HasSuffix(j.Name, "-source") && how == batchv1.JobComplete {
			j.Status.Ready = ptrTo(int32(1))
			pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: containerSum, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Message: testSum}}}}
		} else if len(j.Status.Conditions) == 0 {
			j.Status.Conditions = []batchv1.JobCondition{{Type: how, Status: corev1.ConditionTrue, Message: "x"}}
			pod.Status.Phase = corev1.PodSucceeded
		} else {
			continue
		}
		if err := b.c.Status().Update(b.t.Context(), &j); err != nil {
			b.t.Fatal(err)
		}
		if err := b.c.Create(b.t.Context(), pod); client.IgnoreAlreadyExists(err) != nil {
			b.t.Fatal(err)
		}
		if err := b.c.Status().Update(b.t.Context(), pod); err != nil {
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
	if e := b.etcd(); scaledDown(e) {
		t.Error("etcd was not started again")
	}
	members, same := 0, map[string]bool{}
	for _, j := range b.jobs() {
		if j.Labels[v1.LabelRole] != roleRestore {
			continue
		}
		members++
		pod := j.Spec.Template.Spec
		if !slices.Contains(pod.InitContainers[0].Args, "--sha256="+testSum) {
			t.Errorf("%s does not check the file it fetches: %v", j.Name, pod.InitContainers[0].Args)
		}
		for _, arg := range pod.Containers[0].Command {
			if strings.HasPrefix(arg, "--bump-revision=") || strings.HasPrefix(arg, "--initial-cluster-token=") || strings.HasPrefix(arg, "--initial-cluster=") {
				same[arg] = true
			}
		}
	}
	if members != 3 || len(same) != 3 {
		t.Errorf("%d members were written, with %v: all need the same revision, token and members", members, same)
	}
}

func TestMembersAreWrittenOnlyWhileEtcdIsStopped(t *testing.T) {
	b := newRestoreBench(t, nil)
	b.until(stepWriting, batchv1.JobComplete)
	// The Jobs exist, and etcd comes up. One Job is lost: it must not be made again.
	b.round()
	b.endJobs(batchv1.JobComplete)
	b.round()
	b.moveEtcd()
	if scaledDown(b.etcd()) {
		t.Fatal("etcd did not start after the members were written")
	}
	for _, j := range b.jobs() {
		if strings.HasSuffix(j.Name, "-m1") {
			if err := b.c.Delete(t.Context(), &j); err != nil {
				t.Fatal(err)
			}
		}
	}
	hc, held, _ := b.round()
	rec := hc.Status.Etcd.Restore
	if !held || rec.Result != resultFailed || rec.Step != stepWriting || !strings.Contains(rec.Message, "is gone while etcd runs") || !scaledDown(b.etcd()) {
		t.Errorf("held %v, %+v", held, rec)
	}
	for _, j := range b.jobs() {
		if strings.HasSuffix(j.Name, "-m1") {
			t.Error("a member was written while etcd ran")
		}
	}
}

func TestMembersMustAgree(t *testing.T) {
	b := newRestoreBench(t, func(hc *v1.HostedCluster, _ *appsv1.StatefulSet) {
		hc.Status.Etcd.Snapshots = append([]v1.SnapshotFile{{Name: "before-restore-20261218T010000Z.db"}}, hc.Status.Etcd.Snapshots...)
	})
	b.hashes = answer(5, 6, 5)
	b.until(stepWriting, batchv1.JobComplete)
	b.untilFailed(batchv1.JobComplete)
	hc, held, err := b.round()
	rec := hc.Status.Etcd.Restore
	if !held || !isSpecError(err) || rec.Result != resultFailed || rec.Step != stepWriting || !scaledDown(b.etcd()) {
		t.Fatalf("held %v, %v, %+v: an etcd whose members differ must not get an API server", held, err, rec)
	}
	for _, want := range []string{"do not hold the same state", "is stopped", "before-restore-20261218T010000Z.db", v1.AnnotationRestoreSnapshot} {
		if !strings.Contains(rec.Message, want) {
			t.Errorf("the message lacks %q: %s", want, rec.Message)
		}
	}
	// The way out that the message names: the same annotation again. This time the members agree.
	b.hashes = answer(5, 5, 5)
	hc.Annotations = map[string]string{v1.AnnotationRestoreSnapshot: "before-restore-20261218T010000Z.db"}
	if err := b.c.Update(t.Context(), hc); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // the names of a restore come from the second it began in
	if got := b.until(stepStarting, batchv1.JobComplete); got.Result != resultRunning || !got.WithoutSaving || scaledDown(b.etcd()) {
		t.Errorf("%+v", got)
	}
}

func TestTheQuestionToTheMembersIsNotCutShort(t *testing.T) {
	b := newRestoreBench(t, nil)
	b.until(stepWriting, batchv1.JobComplete)
	// mine marks the Job that asks, and says whether the marked one is still there: one made anew has no mark.
	mine := func() bool {
		for _, j := range b.jobs() {
			if j.Labels[v1.LabelRole] != roleRestoreVerify {
				continue
			}
			marked := j.Annotations["test"] != ""
			j.Annotations = map[string]string{"test": "seen"}
			if err := b.c.Update(t.Context(), &j); err != nil {
				t.Fatal(err)
			}
			return marked
		}
		return false
	}
	for range 10 {
		b.round()
		if slices.ContainsFunc(b.jobs(), func(j batchv1.Job) bool { return j.Labels[v1.LabelRole] == roleRestoreVerify }) {
			break
		}
		b.endJobs(batchv1.JobComplete)
		b.moveEtcd()
	}
	mine()
	// The Job runs for some rounds before it answers.
	for range 3 {
		if hc, _, err := b.round(); err != nil || !mine() || hc.Status.Etcd.Restore.Step != stepWriting {
			t.Fatalf("%v, %+v: the Job that asks the members was removed while it ran", err, hc.Status.Etcd.Restore)
		}
	}
	b.until(stepStarting, batchv1.JobComplete)
}

func TestMembersAreAskedAgain(t *testing.T) {
	b := newRestoreBench(t, nil)
	b.hashes = strings.Replace(answer(5, 5, 5), `"hash_revision":7`, `"hash_revision":8`, 1)
	b.until(stepWriting, batchv1.JobComplete)
	for range 6 {
		b.round()
		b.endJobs(batchv1.JobComplete)
		b.moveEtcd()
	}
	if hc, _, _ := b.round(); hc.Status.Etcd.Restore.Step != stepWriting || hc.Status.Etcd.Restore.Result != resultRunning {
		t.Fatalf("%+v: members that were asked at different revisions say nothing yet", hc.Status.Etcd.Restore)
	}
	b.hashes = answer(5, 5, 5)
	b.until(stepStarting, batchv1.JobComplete)
}

func TestCompareHashes(t *testing.T) {
	one := func(id, hash, compact, rev string) string {
		return `{"Endpoint":"https://m` + id + `:2379","HashKV":{"header":{"member_id":` + id + `,"revision":` + rev + `},"hash":` + hash + `,"compact_revision":` + compact + `,"hash_revision":` + rev + `}}`
	}
	for name, c := range map[string]struct {
		log     string
		members int32
		same    bool
		// failed: the restore must end, asking again does not help.
		failed string
	}{
		"three that agree":           {"[" + one("1", "5", "7", "7") + "," + one("2", "5", "7", "7") + "," + one("3", "5", "7", "7") + "]", 3, true, ""},
		"one alone":                  {"[" + one("1", "5", "7", "7") + "]", 1, true, ""},
		"a warning before":           {`{"level":"warn","msg":"retrying"}` + "\n[" + one("1", "5", "7", "7") + "]\n", 1, true, ""},
		"another hash":               {"[" + one("1", "5", "7", "7") + "," + one("2", "6", "7", "7") + "]", 2, false, "do not hold the same state"},
		"another compaction":         {"[" + one("1", "5", "7", "7") + "," + one("2", "5", "6", "7") + "]", 2, false, "do not hold the same state"},
		"another revision":           {"[" + one("1", "5", "7", "7") + "," + one("2", "9", "7", "8") + "]", 2, false, ""},
		"a member is missing":        {"[" + one("1", "5", "7", "7") + "," + one("2", "5", "7", "7") + "]", 3, false, "2 different etcd members answered, of 3"},
		"one member answered twice":  {"[" + one("1", "5", "7", "7") + "," + one("1", "5", "7", "7") + "]", 2, false, "1 different etcd members answered, of 2"},
		"no hash in the answer":      {`[{"Endpoint":"a","HashKV":{"header":{"member_id":1},"compact_revision":7,"hash_revision":7}}]`, 1, false, "has no hash"},
		"other names for the fields": {`[{"endpoint":"a","hashKV":{"Hash":5}}]`, 1, false, "has no hash"},
		"no revision":                {"[" + one("1", "5", "0", "0") + "]", 1, false, "has no hash"},
		"nothing":                    {"", 1, false, "0 different etcd members answered"},
		"not a list":                 {"Error: context deadline exceeded", 1, false, "0 different etcd members answered"},
		"half a list":                {"[" + one("1", "5", "7", "7") + ",", 1, false, "cannot be read"},
	} {
		t.Run(name, func(t *testing.T) {
			same, err := compareHashes(c.log, c.members)
			failed := (*restoreError)(nil)
			if same != c.same || (err != nil) != (c.failed != "") || err != nil && (!errors.As(err, &failed) || !strings.Contains(err.Error(), c.failed)) {
				t.Errorf("same %v, %v", same, err)
			}
		})
	}
}

func TestWayOut(t *testing.T) {
	files := []v1.SnapshotFile{{Name: "before-restore-20261218T020000Z.db"}, {Name: "etcd-20261218T000000Z.db"}, {Name: "before-restore-20261217T020000Z.db"}}
	for failed, want := range map[string]string{
		"etcd-20261218T000000Z.db":           "or for before-restore-20261218T020000Z.db,",
		"before-restore-20261218T020000Z.db": "or for before-restore-20261217T020000Z.db,",
	} {
		if got := wayOut(failed, files); !strings.Contains(got, want) || !strings.Contains(got, "ask for "+failed+" once more") {
			t.Errorf("%s: %s", failed, got)
		}
	}
	if got := wayOut(testSnapshot, nil); !strings.Contains(got, "another snapshot") {
		t.Error(got)
	}
}

func TestRestoreFails(t *testing.T) {
	t.Run("while saving: the cluster goes on", func(t *testing.T) {
		b := newRestoreBench(t, nil)
		b.untilFailed(batchv1.JobFailed)
		hc, held, err := b.round()
		if rec := hc.Status.Etcd.Restore; held || err != nil || rec.Result != resultFailed || scaledDown(b.etcd()) {
			t.Errorf("held %v, %v, %+v", held, err, rec)
		}
	})
	t.Run("while writing: the cluster stays stopped", func(t *testing.T) {
		b := newRestoreBench(t, nil)
		b.until(stepWriting, batchv1.JobComplete)
		b.untilFailed(batchv1.JobFailed)
		hc, held, err := b.round()
		if !held || !isSpecError(err) || !strings.Contains(err.Error(), "is stopped") {
			t.Fatalf("held %v, %v", held, err)
		}
		// Asked again, it must not try to save what is no longer there.
		hc.Annotations = map[string]string{v1.AnnotationRestoreSnapshot: testSnapshot}
		if err := b.c.Update(t.Context(), hc); err != nil {
			t.Fatal(err)
		}
		if rec := b.round0().Status.Etcd.Restore; rec.Step != stepChecking || rec.Result != resultRunning || !strings.Contains(rec.Message, "is stopped") {
			t.Errorf("%+v", rec)
		}
	})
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
		"no own image": {nil, "--image"},
		"etcd is down": {func(_ *v1.HostedCluster, s *appsv1.StatefulSet) { s.Status.ReadyReplicas = 1 }, "without-saving"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newRestoreBench(t, c.change)
			if c.change == nil {
				b.r.Options.Image = ""
			}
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
