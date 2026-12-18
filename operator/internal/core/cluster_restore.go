package core

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// The steps of a restore, in their order. Until stepStopping nothing has happened to the cluster. The step is in the
// status, so that another controller can go on where one stopped.
const (
	stepSaving   = "Saving"
	stepChecking = "Checking"
	stepStopping = "Stopping"
	stepWriting  = "Writing"
	stepStarting = "Starting"
)

const (
	resultRunning   = "Running"
	resultSucceeded = "Succeeded"
	resultFailed    = "Failed"
)

// withoutSaving, after the file's name, gives up the present state when etcd cannot be asked for it.
const withoutSaving = "without-saving"

// prepareTimeout ends a restore that cannot even begin. The cluster still runs then.
const prepareTimeout = 30 * time.Minute

// annotationMembers, on etcd's StatefulSet, is how many members it was made with: during a restore it has none.
const annotationMembers = "cloister.magesgate.com/members"

// snapshotFile is the name of a finished snapshot. It becomes part of a command: nothing else may pass.
var snapshotFile = regexp.MustCompile(`^(etcd|` + beforeRestore + `)-(\d{8}T\d{6}Z)\.db$`)

// restoreError refuses or ends a restore. Trying the same again does not help.
type restoreError struct{ text string }

func (e *restoreError) Error() string { return e.text }

// parseRestore reads the annotation.
func parseRestore(value string) (file string, lose bool, err error) {
	words := strings.Fields(value)
	if len(words) == 2 && words[1] == withoutSaving {
		words, lose = words[:1], true
	}
	if len(words) != 1 || !snapshotFile.MatchString(words[0]) {
		return "", false, &restoreError{text: fmt.Sprintf("%q is not the name of a snapshot. The names are in status.etcd.snapshots", value)}
	}
	return words[0], lose, nil
}

// restore takes a request, or goes on with the restore that runs. held: the other steps must wait, because the
// cluster is stopped or about to be.
func (r *clusterRun) restore(ctx context.Context) (held bool, err error) {
	etcd := &appsv1.StatefulSet{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: etcdName(r.hc.Name)}, etcd); client.IgnoreNotFound(err) != nil {
		return false, err
	}
	if ask, asked := r.hc.Annotations[v1.AnnotationRestoreSnapshot]; asked {
		return true, r.takeRestore(ctx, ask, etcd)
	}
	rec := r.hc.Status.Etcd.Restore
	switch {
	case rec == nil:
		return false, nil
	case rec.Result == resultFailed && scaledDown(etcd):
		r.waiting = true
		return true, &specError{Field: "etcd.restore", Text: rec.Message}
	case rec.Result != resultRunning:
		return false, nil
	case rec.Step == stepStarting:
		return false, nil // the ordinary steps start the cluster, finishRestore ends this
	}
	r.waiting = true
	next, err := r.restoreStep(ctx, rec, etcd)
	if failed := (*restoreError)(nil); errors.As(err, &failed) {
		return true, r.failRestore(ctx, rec, failed.text)
	}
	if err != nil || next == "" {
		return true, err
	}
	rec.Step, rec.Message = next, restoreMessages[next]
	return true, nil
}

// restoreMessages say what happens, for the status.
var restoreMessages = map[string]string{
	stepSaving:   "Saving the present state. The cluster runs",
	stepChecking: "Loading the snapshot to check it. The cluster runs",
	stepStopping: "Stopping the API server and etcd",
	stepWriting:  "Writing the snapshot to every etcd member. The API server is stopped",
	stepStarting: "Starting etcd and the API server with the state of the snapshot",
}

// takeRestore turns the annotation into a record in the status, in two rounds: the record first, then the annotation
// goes. Only a later round acts, so that one request is never carried out twice.
func (r *clusterRun) takeRestore(ctx context.Context, ask string, etcd *appsv1.StatefulSet) error {
	r.waiting = true
	rec := r.hc.Status.Etcd.Restore
	file, lose, err := parseRestore(ask)
	// While the cluster starts again, another snapshot may be asked for: this one may be what keeps it from starting.
	if rec != nil && rec.Result == resultRunning && rec.Step != stepStarting {
		if err != nil || rec.Snapshot != file {
			r.event(corev1.EventTypeWarning, "RestoreRefused", "Restore", "The snapshot %s is being restored: wait until that has ended", rec.Snapshot)
		}
		return r.dropAnnotation(ctx, v1.AnnotationRestoreSnapshot)
	}
	if err == nil {
		err = r.refuseRestore(ctx, file, lose, etcd)
	}
	if refused := (*restoreError)(nil); errors.As(err, &refused) {
		r.event(corev1.EventTypeWarning, "RestoreRefused", "Restore", "Nothing was restored: %s", refused.text)
		return r.dropAnnotation(ctx, v1.AnnotationRestoreSnapshot)
	}
	if err != nil {
		return err
	}
	step := stepSaving
	if lose || scaledDown(etcd) {
		step = stepChecking // given up, or already saved or given up by the restore that failed before this one
	}
	r.hc.Status.Etcd.Restore = &v1.RestoreRecord{
		Snapshot: file, StartedAt: metav1.Now(), Result: resultRunning, Step: step, WithoutSaving: step == stepChecking, Message: restoreMessages[step],
	}
	r.event(corev1.EventTypeNormal, "RestoreStarted", "Restore", "Restoring the snapshot %s", file)
	return nil
}

// restoreManyMembers lets a restore begin on an etcd of several members. It stays false until every member starts
// from the same bytes: members that load the snapshot from a living etcd, one after the other, came up with
// different revisions on a lab, and such a cluster answers differently from member to member.
var restoreManyMembers = false

// refuseRestore finds reasons not to begin.
func (r *clusterRun) refuseRestore(ctx context.Context, file string, lose bool, etcd *appsv1.StatefulSet) error {
	st := r.hc.Status.Etcd
	known := slices.ContainsFunc(st.Snapshots, func(s v1.SnapshotFile) bool { return s.Name == file })
	err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: snapshotName(r.hc.Name)}, &corev1.PersistentVolumeClaim{})
	switch {
	case r.hc.Spec.Paused:
		return &restoreError{text: "the cluster is paused"}
	case absent(err) || len(st.Snapshots) > 0 && !known:
		return &restoreError{text: "the cluster has no snapshot " + file}
	case err != nil:
		return err
	case etcd.Name == "":
		return &restoreError{text: "the cluster has no etcd yet"}
	case etcdMembers(etcd) > 1 && !restoreManyMembers:
		return &restoreError{text: fmt.Sprintf("this version restores a snapshot only into an etcd of one member, and this one has %d. The snapshot files are on the volume %s", etcdMembers(etcd), snapshotName(r.hc.Name))}
	case !lose && !scaledDown(etcd) && etcd.Status.ReadyReplicas <= etcdMembers(etcd)/2:
		return &restoreError{text: fmt.Sprintf("etcd does not answer, so its present state cannot be saved first. To give that state up, write %q after the name", withoutSaving)}
	}
	return nil
}

func (r *clusterRun) restoreStep(ctx context.Context, rec *v1.RestoreRecord, etcd *appsv1.StatefulSet) (next string, err error) {
	var done bool
	switch rec.Step {
	case stepSaving:
		next = stepChecking
		done, err = r.saveBeforeRestore(ctx, rec)
	case stepChecking:
		next = stepStopping
		done, err = r.loadSnapshot(ctx, rec, etcd)
	case stepStopping:
		next = stepWriting
		done, err = r.stopCluster(ctx, etcd)
	case stepWriting:
		next = stepStarting
		done, err = r.writeMembers(ctx, rec, etcd)
	default:
		return "", &restoreError{text: fmt.Sprintf("unknown step %q", rec.Step)}
	}
	if err != nil || done {
		return next, err
	}
	if (rec.Step == stepSaving || rec.Step == stepChecking) && time.Since(rec.StartedAt.Time) > prepareTimeout {
		return "", &restoreError{text: fmt.Sprintf("the step %s did not end within %s: look at the Jobs in the namespace %s", rec.Step, prepareTimeout, r.cpNS())}
	}
	return "", nil
}

// failRestore ends it. Before etcd was stopped the cluster simply goes on. After that it must not start: a member
// may be half written.
func (r *clusterRun) failRestore(ctx context.Context, rec *v1.RestoreRecord, why string) error {
	if err := r.removeSource(ctx); err != nil {
		return err
	}
	rec.Message = "The snapshot " + rec.Snapshot + " was not restored, and the cluster runs as before: " + why
	if rec.Step == stepStopping || rec.Step == stepWriting {
		rec.Message = "The snapshot " + rec.Snapshot + " was not restored, and the cluster is stopped: " + why + ". Ask for this snapshot again, or for another one"
	}
	rec.Result, rec.Step, rec.CompletedAt = resultFailed, "", ptrTo(metav1.Now())
	r.event(corev1.EventTypeWarning, "RestoreFailed", "Restore", "%s", rec.Message)
	return nil
}

// saveBeforeRestore keeps the present state as a snapshot of its own, which the rotation leaves alone. The schedule
// stops, so that it cannot remove the file that is about to be read.
func (r *clusterRun) saveBeforeRestore(ctx context.Context, rec *v1.RestoreRecord) (bool, error) {
	if err := r.suspendSnapshots(ctx); err != nil {
		return false, err
	}
	l := &batchv1.JobList{}
	if err := r.List(ctx, l, client.InNamespace(r.cpNS()), client.MatchingLabels(clusterLabels(r.hc.Name, roleSnapshot))); err != nil {
		return false, err
	}
	name := restoreName(r.hc.Name, rec) + "-save"
	for _, j := range l.Items {
		if j.Name != name && snapshotRecord(&j).Result == resultRunning {
			return false, nil
		}
	}
	rel, err := releaseFor(r.version())
	if err != nil {
		return false, err
	}
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.cpNS(), Labels: clusterLabels(r.hc.Name, roleSnapshot)},
		Spec:       snapshotJob(r.hc, rel.Etcd, beforeRestore, rec.Snapshot),
	}
	done, err := r.runJob(ctx, job)
	if err != nil || !done {
		return false, err
	}
	return true, r.readSnapshotList(ctx, name)
}

func (r *clusterRun) suspendSnapshots(ctx context.Context) error {
	cron := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: snapshotName(r.hc.Name), Namespace: r.cpNS()}}
	err := r.Get(ctx, client.ObjectKeyFromObject(cron), cron)
	if err != nil || cron.Spec.Suspend != nil && *cron.Spec.Suspend {
		return client.IgnoreNotFound(err)
	}
	old := cron.DeepCopy()
	cron.Spec.Suspend = ptrTo(true)
	return r.Patch(ctx, cron, client.MergeFrom(old), client.FieldOwner(v1.FieldOwner))
}

// loadSnapshot starts an etcd of its own from the file. That checks the file before anything is stopped, and gives
// the members a place to fetch it from: the volume with the snapshots may be on another machine than theirs.
func (r *clusterRun) loadSnapshot(ctx context.Context, rec *v1.RestoreRecord, etcd *appsv1.StatefulSet) (bool, error) {
	// Also without "Saving" before it.
	if err := r.suspendSnapshots(ctx); err != nil {
		return false, err
	}
	if err := r.applyEtcdCertificates(ctx); err != nil {
		return false, err
	}
	objs := []client.Object{restoreSourceService(r.hc.Name)}
	for _, p := range restorePolicies(r.hc.Name) {
		objs = append(objs, p)
	}
	if err := apply(ctx, r.Client, objs...); err != nil {
		return false, err
	}
	job := restoreSourceJob(r.hc, rec, etcd.Spec.Template.Spec.Containers[0].Image)
	_, err := r.runJob(ctx, job)
	if failed := (*restoreError)(nil); errors.As(err, &failed) {
		return false, &restoreError{text: fmt.Sprintf("the file is missing or damaged. The log of the Job %s in %s says more", job.Name, job.Namespace)}
	}
	if err != nil {
		return false, err
	}
	have := &batchv1.Job{}
	if err := r.Get(ctx, client.ObjectKeyFromObject(job), have); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	return have.Status.Ready != nil && *have.Status.Ready > 0, nil
}

// stopCluster stops what writes to etcd, then etcd. Cluster API is paused before: without an API server it would
// take every node for a broken one.
func (r *clusterRun) stopCluster(ctx context.Context, etcd *appsv1.StatefulSet) (bool, error) {
	if err := r.pause(ctx); err != nil {
		return false, err
	}
	r.condition(v1.ConditionControlPlaneReady, false, "Restoring", "Stopped, to restore a snapshot")
	r.hc.Status.ControlPlane.Ready = 0
	tcp := newObject(gvkTenantControlPlane, r.cpNS(), tcpName(r.hc.Name))
	stop := client.RawPatch("application/merge-patch+json", []byte(`{"spec":{"controlPlane":{"deployment":{"replicas":0}}}}`))
	if err := r.Patch(ctx, tcp, stop, client.FieldOwner(v1.FieldOwner)); client.IgnoreNotFound(err) != nil {
		return false, fmt.Errorf("stop the control plane: %w", err)
	}
	servers := &appsv1.Deployment{}
	err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: tcpName(r.hc.Name)}, servers)
	if client.IgnoreNotFound(err) != nil {
		return false, err
	}
	if err == nil && (servers.Spec.Replicas == nil || *servers.Spec.Replicas > 0 || servers.Status.ObservedGeneration < servers.Generation || servers.Status.Replicas > 0) {
		return false, nil
	}
	r.condition(v1.ConditionEtcdReady, false, "Restoring", "Stopped, to restore a snapshot")
	r.hc.Status.Etcd.Ready = 0
	if !scaledDown(etcd) {
		// Only the number: the rest of the StatefulSet, with the count it was made with, stays.
		patch := fmt.Sprintf(`{"metadata":{"annotations":{%q:%q}},"spec":{"replicas":0}}`, annotationMembers, strconv.Itoa(int(etcdMembers(etcd))))
		return false, r.Patch(ctx, etcd.DeepCopy(), client.RawPatch("application/merge-patch+json", []byte(patch)), client.FieldOwner(v1.FieldOwner))
	}
	return etcd.Status.ObservedGeneration >= etcd.Generation && etcd.Status.Replicas == 0, nil
}

// writeMembers gives every member the same state under its own name.
func (r *clusterRun) writeMembers(ctx context.Context, rec *v1.RestoreRecord, etcd *appsv1.StatefulSet) (bool, error) {
	all := true
	for i := range int(etcdMembers(etcd)) {
		done, err := r.runJob(ctx, restoreMemberJob(r.hc, rec, etcd.Spec.Template.Spec.Containers[0].Image, i, etcdMembers(etcd)))
		if err != nil {
			return false, err
		}
		all = all && done
	}
	if !all {
		return false, nil
	}
	// What this controller knows about the inside is no longer true.
	r.addons.forget(r.hc.Name)
	if _, err := deleteAndCheck(ctx, r.Client, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: autoscalerName(r.hc.Name), Namespace: r.cpNS()}}); err != nil {
		return false, err
	}
	return true, r.removeSource(ctx)
}

// runJob starts a Job once and says whether it has succeeded.
func (r *clusterRun) runJob(ctx context.Context, job *batchv1.Job) (done bool, err error) {
	have := &batchv1.Job{}
	err = r.Get(ctx, client.ObjectKeyFromObject(job), have)
	if absent(err) {
		if err := r.Create(ctx, job.DeepCopy()); err != nil && !apierrors.IsAlreadyExists(err) {
			return false, err
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch rec := snapshotRecord(have); rec.Result {
	case resultSucceeded:
		return true, nil
	case resultFailed:
		return false, &restoreError{text: rec.Message}
	}
	return false, nil
}

// removeSource removes the temporary etcd. Jobs that have ended stay a day, for who wants to read their logs.
func (r *clusterRun) removeSource(ctx context.Context) error {
	objs := []client.Object{restoreSourceService(r.hc.Name)}
	job := &batchv1.Job{}
	err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: restoreName(r.hc.Name, r.hc.Status.Etcd.Restore) + "-source"}, job)
	if client.IgnoreNotFound(err) != nil {
		return err
	}
	if err == nil && snapshotRecord(job).Result == resultRunning {
		objs = append(objs, job)
	}
	for _, o := range objs {
		if _, err := deleteAndCheck(ctx, r.Client, o); err != nil {
			return err
		}
	}
	return nil
}

// dropAnnotation removes a request that was read. The status of this round stays: the answer brings back the old one.
func (r *clusterRun) dropAnnotation(ctx context.Context, name string) error {
	old := r.hc.DeepCopy()
	changed := r.hc.DeepCopy()
	delete(changed.Annotations, name)
	if err := r.Patch(ctx, changed, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{})); err != nil {
		return err
	}
	r.hc.ObjectMeta = changed.ObjectMeta
	return nil
}

func scaledDown(etcd *appsv1.StatefulSet) bool {
	return etcd.Spec.Replicas != nil && *etcd.Spec.Replicas == 0
}

// etcdMembers is how many members etcd was made with.
func etcdMembers(etcd *appsv1.StatefulSet) int32 {
	if n, err := strconv.ParseInt(etcd.Annotations[annotationMembers], 10, 32); err == nil && n > 0 {
		return int32(n)
	}
	if etcd.Spec.Replicas != nil {
		return *etcd.Spec.Replicas
	}
	return 0
}
