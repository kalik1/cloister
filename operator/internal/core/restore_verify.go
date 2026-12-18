package core

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// LogReader reads what a container has written.
type LogReader interface {
	Log(ctx context.Context, namespace, pod, container string) (string, error)
}

// logLimit is more than the answer of any number of etcd members.
const logLimit = int64(256 << 10)

type podLogs struct{ pods kubernetes.Interface }

// NewLogReader reads logs through the API server.
func NewLogReader(cfg *rest.Config) (LogReader, error) {
	c, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &podLogs{pods: c}, nil
}

func (l *podLogs) Log(ctx context.Context, namespace, pod, container string) (string, error) {
	raw, err := l.pods.CoreV1().Pods(namespace).GetLogs(pod, &corev1.PodLogOptions{Container: container, LimitBytes: ptrTo(logLimit)}).DoRaw(ctx)
	if err != nil {
		return "", fmt.Errorf("read the log of the pod %s/%s: %w", namespace, pod, err)
	}
	return string(raw), nil
}

// memberHash is one member's answer to "etcdctl endpoint hashkv --write-out=json". Pointers: a field that is missing
// must not count as a zero that all members share.
type memberHash struct {
	Endpoint string `json:"Endpoint"`
	HashKV   struct {
		Header struct {
			MemberID *uint64 `json:"member_id"`
		} `json:"header"`
		Hash            *uint32 `json:"hash"`
		CompactRevision *int64  `json:"compact_revision"`
		HashRevision    *int64  `json:"hash_revision"`
	} `json:"HashKV"`
}

// compareHashes reads the answers of the members after a restore. same: every member holds the same keys at the
// same revision, which is the second answer. Not same, without an error: they were asked at different revisions,
// which says nothing; ask again. A restoreError: they differ, or the answer is not the one of all members. Such an
// etcd must not get an API server: it would answer differently from member to member.
func compareHashes(log string, members int32) (same bool, revision int64, err error) {
	var answers []memberHash
	for line := range strings.Lines(log) {
		// etcdctl writes warnings to the same log. The answer is the line that is a list.
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "[") {
			answers = nil
			if err := json.Unmarshal([]byte(line), &answers); err != nil {
				return false, 0, &restoreError{text: fmt.Sprintf("the answer of etcd to the question for its hashes cannot be read: %v", err)}
			}
		}
	}
	var ids []uint64
	for _, a := range answers {
		h := a.HashKV
		if h.Header.MemberID == nil || h.Hash == nil || h.CompactRevision == nil || h.HashRevision == nil || *h.HashRevision <= 0 {
			return false, 0, &restoreError{text: fmt.Sprintf("the answer of the etcd member %s has no hash or no revision", a.Endpoint)}
		}
		if !slices.Contains(ids, *h.Header.MemberID) {
			ids = append(ids, *h.Header.MemberID)
		}
	}
	if len(answers) != int(members) || len(ids) != int(members) {
		return false, 0, &restoreError{text: fmt.Sprintf("%d different etcd members answered, of %d", len(ids), members)}
	}
	first := answers[0].HashKV
	for _, a := range answers[1:] {
		if *a.HashKV.HashRevision != *first.HashRevision {
			return false, 0, nil
		}
	}
	for _, a := range answers[1:] {
		if h := a.HashKV; *h.Hash != *first.Hash || *h.CompactRevision != *first.CompactRevision {
			return false, 0, &restoreError{text: fmt.Sprintf(
				"the etcd members do not hold the same state after the restore: at revision %d, %s has the hash %d (compacted at %d) and %s has %d (compacted at %d)",
				*first.HashRevision, answers[0].Endpoint, *first.Hash, *first.CompactRevision, a.Endpoint, *h.Hash, *h.CompactRevision)}
		}
	}
	return true, *first.HashRevision, nil
}

// checksum is what "cloister snapshot sum" writes.
var checksum = regexp.MustCompile(`^[0-9a-f]{64}$`)

// offeredFile is what the members need to know about the file that the source offers.
type offeredFile struct {
	// Sum is the SHA-256 of the file.
	Sum string
	// Revision is the newest revision in it.
	Revision int64
}

// offered reads both from the source's pod, or says that they are not known yet. The checksum is written last: when
// it is there, etcd's tool has said the revision.
func (r *clusterRun) offered(ctx context.Context, job string) (file offeredFile, known bool, err error) {
	pods, err := r.jobPods(ctx, job)
	if err != nil {
		return file, false, err
	}
	for _, p := range pods {
		for _, c := range p.Status.InitContainerStatuses {
			t := c.State.Terminated
			if c.Name != containerSum || t == nil || t.ExitCode != 0 || !checksum.MatchString(strings.TrimSpace(t.Message)) {
				continue
			}
			log, err := r.Logs.Log(ctx, p.Namespace, p.Name, containerRevision)
			if err != nil {
				return file, false, err
			}
			revision, err := readRevision(log)
			return offeredFile{Sum: strings.TrimSpace(t.Message), Revision: revision}, err == nil, err
		}
	}
	return file, false, nil
}

// readRevision reads the answer of "etcdutl snapshot status --write-out=json". The tool writes other lines to the
// same log: the answer is the one with a revision.
func readRevision(log string) (int64, error) {
	for line := range strings.Lines(log) {
		var status struct {
			Revision *int64 `json:"revision"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &status) == nil && status.Revision != nil && *status.Revision >= 0 {
			return *status.Revision, nil
		}
	}
	return 0, &restoreError{text: "etcd's tool did not say which revision the snapshot holds, so the restore cannot be placed above what clients have seen. The log of the container " + containerRevision + " of the restore's source Job says more"}
}

func (r *clusterRun) jobPods(ctx context.Context, job string) ([]corev1.Pod, error) {
	l := &corev1.PodList{}
	if err := r.List(ctx, l, client.InNamespace(r.cpNS()), client.MatchingLabels{batchv1.JobNameLabel: job}); err != nil {
		return nil, err
	}
	return l.Items, nil
}

// membersAgree runs the check that ends a restore: only an etcd whose members hold the same may get an API server.
// The revision they agree on is kept: the next restore must start above it.
func (r *clusterRun) membersAgree(ctx context.Context, job *batchv1.Job, members int32) (bool, error) {
	done, err := r.runJob(ctx, job)
	if err != nil || !done {
		return false, err
	}
	pods, err := r.jobPods(ctx, job.Name)
	if err != nil {
		return false, err
	}
	for _, p := range pods {
		if p.Status.Phase != corev1.PodSucceeded {
			continue
		}
		log, err := r.Logs.Log(ctx, p.Namespace, p.Name, containerHashes)
		if err != nil {
			return false, err
		}
		same, revision, err := compareHashes(log, members)
		if same {
			r.hc.Status.Etcd.RestoredRevision = revision
		}
		if err != nil || same {
			return same, err
		}
	}
	// No answer that can be compared: the Job goes, and the next round asks again.
	_, err = deleteAndCheck(ctx, r.Client, job)
	return false, err
}
