package core

import (
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// A client that has seen a revision must never be given a lower one: its watches would stay silent.
func TestRevisionsNeverGoBack(t *testing.T) {
	first := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	// The revision after a restore of a snapshot at 5,000,000 that began at "first".
	restored := 5_000_000 + first.Unix()*1000
	for name, c := range map[string]struct {
		restored, snapshot int64
		// written since the last restore, or since the cluster was made
		written int64
		after   time.Duration
	}{
		"a cluster that never had a restore":       {restored: 0, snapshot: 40_000, written: 50_000},
		"an older snapshot, ten minutes later":     {restored: restored, snapshot: 1_000_000, written: 600_000, after: 10 * time.Minute},
		"the copy from before that restore":        {restored: restored, snapshot: 4_999_990, written: 20, after: time.Minute},
		"the newest snapshot, taken after it":      {restored: restored, snapshot: restored + 100_000, written: 300_000, after: time.Hour},
		"a snapshot from two restores ago":         {restored: 2 * restored, snapshot: restored + 7, written: 5, after: time.Hour},
		"a file that holds no revision of its own": {restored: restored, snapshot: 0, written: 1, after: time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &v1.RestoreRecord{StartedAt: metav1.NewTime(first.Add(c.after))}
			seen := c.restored + c.written
			got := c.snapshot + revisionBump(rec, c.restored, c.snapshot)
			if got <= seen {
				t.Errorf("etcd would start at revision %d, and clients have seen %d", got, seen)
			}
			if most := max(c.restored, c.snapshot) + rec.StartedAt.Unix()*1000; got > most {
				t.Errorf("etcd would start at revision %d: more than %d wastes the revisions there are", got, most)
			}
		})
	}
}

// The revisions must last for the life of a cluster, whatever is restored. A bump that does not know the snapshot's
// own revision doubles it with every restore of a new snapshot, and 63 bits end after some twenty.
func TestRevisionsLastForManyRestores(t *testing.T) {
	at := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	var restored, before int64
	revision := int64(1000)
	for i := range 2000 {
		at = at.Add(time.Hour)
		// In turn: the newest snapshot, and the copy from before the last restore.
		snapshot := revision
		if i%2 == 1 {
			snapshot = before
		}
		before = revision
		restored = snapshot + revisionBump(&v1.RestoreRecord{StartedAt: metav1.NewTime(at)}, restored, snapshot)
		if restored <= revision {
			t.Fatalf("restore %d goes back from %d to %d", i, revision, restored)
		}
		revision = restored + 3_000_000
	}
	if revision > math.MaxInt64/1000 {
		t.Errorf("after 2000 restores the revision is %d: the next thousand times as many would not fit", revision)
	}
}

func TestReadRevision(t *testing.T) {
	for name, c := range map[string]struct {
		log  string
		want int64
	}{
		"the answer":           {`{"hash":3422786841,"revision":568,"totalKey":812,"totalSize":4096000,"version":"3.6.0"}` + "\n", 568},
		"a warning before":     {`{"level":"warn","ts":"2026-12-18T03:00:00Z","msg":"slow"}` + "\n" + `{"hash":1,"revision":9,"totalKey":1,"totalSize":1}`, 9},
		"an empty store":       {`{"hash":1,"revision":0,"totalKey":0,"totalSize":1}`, 0},
		"nothing":              {"", -1},
		"a table":              {"| HASH | REVISION |\n| 1 | 568 |\n", -1},
		"no revision":          {`{"hash":1,"totalKey":1}`, -1},
		"a revision below 0":   {`{"revision":-5}`, -1},
		"a revision in a text": {`{"revision":"568"}`, -1},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := readRevision(c.log)
			if c.want < 0 && (err == nil || !strings.Contains(err.Error(), "which revision")) || c.want >= 0 && (err != nil || got != c.want) {
				t.Errorf("%d, %v", got, err)
			}
		})
	}
}

// bumps are the bumps that the Jobs of the members of the restore that runs were given.
func (b *restoreBench) bumps(rec *v1.RestoreRecord) map[int64]bool {
	out := map[int64]bool{}
	for _, j := range b.jobs() {
		if j.Labels[v1.LabelRole] != roleRestore || !strings.HasPrefix(j.Name, restoreName("demo", rec)) {
			continue
		}
		for _, arg := range j.Spec.Template.Spec.Containers[0].Command {
			if value, found := strings.CutPrefix(arg, "--bump-revision="); found {
				n, err := strconv.ParseInt(value, 10, 64)
				if err != nil {
					b.t.Fatal(err)
				}
				out[n] = true
			}
		}
	}
	return out
}

func TestTheNextRestoreStartsAboveTheLast(t *testing.T) {
	b := newRestoreBench(t, nil)
	b.status = `{"hash":1,"revision":5000000,"totalKey":9,"totalSize":4096}`
	b.hashes = strings.ReplaceAll(answer(5, 5, 5), `"hash_revision":7`, `"hash_revision":9000000`)
	rec := b.until(stepStarting, batchv1.JobComplete)
	step := rec.StartedAt.Unix() * 1000
	if got := b.bumps(rec); len(got) != 1 || !got[step] {
		t.Errorf("the members of a first restore were lifted by %v, not by %d", got, step)
	}
	if got := b.round0().Status.Etcd.RestoredRevision; got != 9_000_000 {
		t.Fatalf("the members agreed at revision 9000000, and %d is kept", got)
	}
	// An older snapshot is asked for: it holds nothing of what the first restore added.
	b.status = `{"hash":1,"revision":1000000,"totalKey":9,"totalSize":4096}`
	b.askAgain(testSnapshot)
	rec = b.until(stepStarting, batchv1.JobComplete)
	want := 9_000_000 - 1_000_000 + rec.StartedAt.Unix()*1000
	if got := b.bumps(rec); len(got) != 1 || !got[want] {
		t.Errorf("the members of the second restore were lifted by %v, not by %d: below it, clients see a revision go back", got, want)
	}
}

func TestARestoreNeedsTheRevisionOfItsFile(t *testing.T) {
	b := newRestoreBench(t, nil)
	b.status = "Error: unknown flag\n"
	rec := b.untilFailed(batchv1.JobComplete)
	if rec.Step != stepChecking || !strings.Contains(rec.Message, "which revision") || !strings.Contains(rec.Message, "runs as before") || scaledDown(b.etcd()) {
		t.Errorf("etcd stopped %v, %+v", scaledDown(b.etcd()), rec)
	}
}
