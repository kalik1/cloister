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

// prepareTimeout ends a restore that cannot even begin. The cluster still runs then. writeTimeout ends one that
// stopped the cluster and does not come further: it is long, because the way out is another restore.
const (
	prepareTimeout = 30 * time.Minute
	writeTimeout   = 2 * time.Hour
)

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
	case stoppedByRestore(rec):
		// Nothing starts it but another restore: a member may be half written, or the members may differ.
		r.waiting = true
		if err := r.scaleEtcd(ctx, etcd, 0); err != nil {
			return true, err
		}
		return true, &specError{Field: "etcd.restore", Text: rec.Message}
	case rec.Result != resultRunning:
		return false, nil
	case rec.Step == stepStarting:
		return false, nil // the ordinary steps start the cluster, finishRestore ends this
	}
	r.waiting = true
	next, err := r.restoreStep(ctx, rec, etcd)
	if failed := (*restoreError)(nil); errors.As(err, &failed) {
		return true, r.failRestore(ctx, rec, etcd, failed.text)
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
	stepChecking: "Checking the snapshot file. The cluster runs",
	stepStopping: "Stopping the API server and etcd",
	stepWriting:  "Writing the snapshot to every etcd member. The API server is stopped",
	stepStarting: "Starting the API server with the state of the snapshot",
}

// Messages of a step that differ from the usual one.
const (
	messageCheckingStopped = "Checking the snapshot file. The cluster is stopped by the restore that failed before"
	messageOldWriters      = "Waiting until what the restore before left behind is gone. Nothing is changed meanwhile"
	messageSnapshotRuns    = "Waiting until no snapshot runs: one that ends removes old files, and the file to restore is read after that"
	messageStartingEtcd    = "Starting etcd with the state of the snapshot. The API server is stopped"
	messageComparing       = "Checking that every etcd member holds the same state. The API server is stopped"
)

// stoppedByRestore: the restore failed after it had stopped the cluster. The record says so, not the state of
// etcd, which the check at the end starts again.
func stoppedByRestore(rec *v1.RestoreRecord) bool {
	return rec != nil && rec.Result == resultFailed && (rec.Step == stepStopping || rec.Step == stepWriting)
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
	step, message := stepSaving, restoreMessages[stepSaving]
	if lose {
		step, message = stepChecking, restoreMessages[stepChecking] // given up
	}
	if stoppedByRestore(rec) {
		step, message = stepChecking, messageCheckingStopped // already saved or given up by the restore that failed before this one
	}
	r.hc.Status.Etcd.Restore = &v1.RestoreRecord{
		Snapshot: file, StartedAt: metav1.Now(), Result: resultRunning, Step: step, WithoutSaving: step == stepChecking, Message: message,
	}
	r.event(corev1.EventTypeNormal, "RestoreStarted", "Restore", "Restoring the snapshot %s", file)
	return nil
}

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
	case r.Options.Image == "":
		return &restoreError{text: "the controller does not know Cloister's own image, which moves the snapshot to the etcd members: start it with --image"}
	case !lose && !stoppedByRestore(st.Restore) && etcd.Status.ReadyReplicas <= etcdMembers(etcd)/2:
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
	limit := writeTimeout
	if rec.Step == stepSaving || rec.Step == stepChecking {
		limit = prepareTimeout
	}
	if time.Since(rec.StartedAt.Time) > limit {
		return "", &restoreError{text: fmt.Sprintf("the step %s did not end within %s: look at the Jobs and the pods in the namespace %s", rec.Step, limit, r.cpNS())}
	}
	return "", nil
}

// failRestore ends it. Before etcd was stopped the cluster simply goes on. After that it must not start: a member
// may be half written, or the members may differ. The step stays in the record: it says how far the restore came.
func (r *clusterRun) failRestore(ctx context.Context, rec *v1.RestoreRecord, etcd *appsv1.StatefulSet, why string) error {
	if err := r.removeSource(ctx); err != nil {
		return err
	}
	// A Job that is left would fetch the file of the next restore and write beside that restore's own Job.
	if _, err := r.removeWriters(ctx); err != nil {
		return err
	}
	rec.Result, rec.CompletedAt = resultFailed, ptrTo(metav1.Now())
	if (rec.Step == stepSaving || rec.Step == stepChecking) && scaledDown(etcd) {
		// The restore before this one left the cluster stopped, and this one ended before its own stop. Nothing but a
		// restore sets etcd to no members. The cluster is as stopped as before, and the step of a failed restore is
		// what says so: without this the ordinary steps would start members that may be half written.
		rec.Step = stepStopping
	}
	rec.Message = "The snapshot " + rec.Snapshot + " was not restored, and the cluster runs as before: " + why
	if stoppedByRestore(rec) {
		if err := r.removeRunning(ctx, "-verify"); err != nil {
			return err
		}
		if err := r.scaleEtcd(ctx, etcd, 0); err != nil {
			return err
		}
		rec.Message = "The snapshot " + rec.Snapshot + " was not restored, and the cluster is stopped: " + why + ". " + wayOut(rec.Snapshot, r.hc.Status.Etcd.Snapshots)
	}
	r.event(corev1.EventTypeWarning, "RestoreFailed", "Restore", "%s", rec.Message)
	return nil
}

// wayOut tells how a cluster that a failed restore has stopped is started again.
func wayOut(failed string, files []v1.SnapshotFile) string {
	text := "Only a restore starts it again: ask for " + failed + " once more"
	// The newest first: that is the copy of the state this restore, or the failed one before it, began with.
	for _, f := range files {
		if strings.HasPrefix(f.Name, beforeRestore+"-") && f.Name != failed {
			return text + ", or for " + f.Name + ", the newest copy that was saved before a restore, with the same annotation " + v1.AnnotationRestoreSnapshot
		}
	}
	return text + ", or for another snapshot, with the same annotation " + v1.AnnotationRestoreSnapshot
}

// scaleEtcd changes only the number of pods: the rest of the StatefulSet, with the count it was made with, stays.
func (r *clusterRun) scaleEtcd(ctx context.Context, etcd *appsv1.StatefulSet, replicas int32) error {
	if etcd.Name == "" || etcd.Spec.Replicas != nil && *etcd.Spec.Replicas == replicas {
		return nil
	}
	patch := fmt.Sprintf(`{"metadata":{"annotations":{%q:%q}},"spec":{"replicas":%d}}`, annotationMembers, strconv.Itoa(int(etcdMembers(etcd))), replicas)
	if err := r.Patch(ctx, etcd.DeepCopy(), client.RawPatch("application/merge-patch+json", []byte(patch)), client.FieldOwner(v1.FieldOwner)); err != nil {
		return fmt.Errorf("set etcd to %d members: %w", replicas, err)
	}
	return nil
}

// saveBeforeRestore keeps the present state as a snapshot of its own, which the rotation leaves alone. The schedule
// stops, so that it cannot remove the file that is about to be read.
func (r *clusterRun) saveBeforeRestore(ctx context.Context, rec *v1.RestoreRecord) (bool, error) {
	name := restoreName(r.hc.Name, rec) + "-save"
	if quiet, err := r.snapshotsQuiet(ctx, name); err != nil || !quiet {
		return false, err
	}
	rel, err := releaseFor(r.version())
	if err != nil {
		return false, err
	}
	member, err := r.snapshotMember(ctx)
	if err != nil {
		return false, err
	}
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.cpNS(), Labels: clusterLabels(r.hc.Name, roleSnapshot)},
		Spec:       snapshotJob(r.hc, rel.Etcd, member, beforeRestore, rec.Snapshot),
	}
	done, err := r.runJob(ctx, job)
	if err != nil || !done {
		return false, err
	}
	return true, r.readSnapshotList(ctx, name)
}

// snapshotsQuiet stops the schedule and says when no snapshot Job runs but the one named. A snapshot ends with the
// rotation, which removes old files: the file to restore is read only after the last of them. The round that stops
// the schedule never says yes: a Job that the schedule started in the same moment is seen in the next one.
func (r *clusterRun) snapshotsQuiet(ctx context.Context, except string) (bool, error) {
	stopped, err := r.suspendSnapshots(ctx)
	if err != nil || !stopped {
		return false, err
	}
	l := &batchv1.JobList{}
	if err := r.List(ctx, l, client.InNamespace(r.cpNS()), client.MatchingLabels(clusterLabels(r.hc.Name, roleSnapshot))); err != nil {
		return false, err
	}
	for _, j := range l.Items {
		if j.Name != except && snapshotRecord(&j).Result == resultRunning {
			return false, nil
		}
	}
	return true, nil
}

// suspendSnapshots stops the schedule. stopped: it was stopped already before this call, or there is none.
func (r *clusterRun) suspendSnapshots(ctx context.Context) (stopped bool, err error) {
	cron := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: snapshotName(r.hc.Name), Namespace: r.cpNS()}}
	err = r.Get(ctx, client.ObjectKeyFromObject(cron), cron)
	if err != nil || cron.Spec.Suspend != nil && *cron.Spec.Suspend {
		return err == nil || absent(err), client.IgnoreNotFound(err)
	}
	old := cron.DeepCopy()
	cron.Spec.Suspend = ptrTo(true)
	return false, r.Patch(ctx, cron, client.MergeFrom(old), client.FieldOwner(v1.FieldOwner))
}

// removeWriters removes the Jobs that write to etcd's members and have not ended, and says when none of their pods is
// left. Such a Job keeps trying to fetch the file. The next restore offers its file under the same name, so the Job
// of the restore before would fetch that, and write to a member with the old token beside the new Job.
func (r *clusterRun) removeWriters(ctx context.Context) (gone bool, err error) {
	writers := client.MatchingLabels(clusterLabels(r.hc.Name, roleRestore))
	jobs := &batchv1.JobList{}
	if err := r.List(ctx, jobs, client.InNamespace(r.cpNS()), writers); err != nil {
		return false, err
	}
	gone = true
	for i := range jobs.Items {
		j := &jobs.Items[i]
		if snapshotRecord(j).Result != resultRunning {
			continue
		}
		gone = false
		if j.DeletionTimestamp != nil {
			continue
		}
		if err := r.Delete(ctx, j, client.PropagationPolicy(metav1.DeletePropagationBackground)); client.IgnoreNotFound(err) != nil {
			return false, fmt.Errorf("remove the Job %s of a restore that failed: %w", j.Name, err)
		}
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(r.cpNS()), writers); err != nil {
		return false, err
	}
	for _, p := range pods.Items {
		if p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed {
			gone = false
		}
	}
	return gone, nil
}

// loadSnapshot checks the file before anything is stopped, and gives the members a place to fetch it from: the
// volume with the snapshots may be on another machine than theirs. What is offered is the file itself. An etcd that
// runs from it would not do: it goes on working (leases end), so that members who ask it one after the other get
// different states.
func (r *clusterRun) loadSnapshot(ctx context.Context, rec *v1.RestoreRecord, etcd *appsv1.StatefulSet) (bool, error) {
	// Only a restore that failed after its stop leaves any, and this is the first step of the one that follows it.
	if gone, err := r.removeWriters(ctx); err != nil || !gone {
		rec.Message = messageOldWriters
		return false, err
	}
	// Also without "Saving" before it.
	if quiet, err := r.snapshotsQuiet(ctx, ""); err != nil || !quiet {
		rec.Message = messageSnapshotRuns
		return false, err
	}
	rec.Message = restoreMessages[stepChecking]
	if scaledDown(etcd) {
		rec.Message = messageCheckingStopped
	}
	if err := r.applyEtcdCertificates(ctx); err != nil {
		return false, err
	}
	own, err := r.ownImage(ctx)
	if err != nil {
		return false, err
	}
	objs := []client.Object{restoreSourceService(r.hc.Name)}
	for _, p := range restorePolicies(r.hc.Name) {
		objs = append(objs, p)
	}
	if err := apply(ctx, r.Client, objs...); err != nil {
		return false, err
	}
	job := restoreSourceJob(r.hc, rec, etcdImage(etcd), own)
	_, err = r.runJob(ctx, job)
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
	_, known, err := r.offered(ctx, job.Name)
	return known && have.Status.Ready != nil && *have.Status.Ready > 0, err
}

func etcdImage(etcd *appsv1.StatefulSet) string { return etcd.Spec.Template.Spec.Containers[0].Image }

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
		return false, r.scaleEtcd(ctx, etcd, 0)
	}
	return etcdStopped(etcd), nil
}

// etcdStopped: no pod of etcd is left that could have a member's data open.
func etcdStopped(etcd *appsv1.StatefulSet) bool {
	return scaledDown(etcd) && etcd.Status.ObservedGeneration >= etcd.Generation && etcd.Status.Replicas == 0
}

// writeMembers gives every member the same state under its own name, starts etcd, and lets the restore go on only
// when the members say that they hold the same.
func (r *clusterRun) writeMembers(ctx context.Context, rec *v1.RestoreRecord, etcd *appsv1.StatefulSet) (bool, error) {
	members := etcdMembers(etcd)
	written, err := r.writeJobs(ctx, rec, etcd, members)
	if err != nil || !written {
		return false, err
	}
	if err := r.removeSource(ctx); err != nil {
		return false, err
	}
	if scaledDown(etcd) {
		rec.Message = messageStartingEtcd
		return false, r.scaleEtcd(ctx, etcd, members)
	}
	if etcd.Status.ObservedGeneration < etcd.Generation || etcd.Status.ReadyReplicas < members {
		rec.Message = messageStartingEtcd
		return false, nil
	}
	rec.Message = messageComparing
	same, err := r.membersAgree(ctx, restoreVerifyJob(r.hc, rec, etcdImage(etcd), members), members)
	if err != nil || !same {
		return false, err
	}
	// What this controller knows about the inside is no longer true.
	r.addons.forget(r.hc.Name)
	_, err = deleteAndCheck(ctx, r.Client, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: autoscalerName(r.hc.Name), Namespace: r.cpNS()}})
	return err == nil, err
}

// writeJobs runs one Job for every member and says when all have ended well. A Job is only ever started while etcd
// is stopped: one that wrote under a running member would destroy it.
func (r *clusterRun) writeJobs(ctx context.Context, rec *v1.RestoreRecord, etcd *appsv1.StatefulSet, members int32) (bool, error) {
	var missing []int
	written := true
	for i := range int(members) {
		job := &batchv1.Job{}
		err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: restoreMemberJobName(r.hc.Name, rec, i)}, job)
		if absent(err) {
			missing = append(missing, i)
			continue
		}
		if err != nil {
			return false, err
		}
		switch state := snapshotRecord(job); state.Result {
		case resultFailed:
			return false, &restoreError{text: fmt.Sprintf("an etcd member was not written (%s)", state.Message)}
		case resultRunning:
			written = false
		}
	}
	if len(missing) == 0 {
		return written, nil
	}
	if !etcdStopped(etcd) {
		if scaledDown(etcd) {
			return false, nil // its last pods are still going
		}
		return false, &restoreError{text: fmt.Sprintf("the Job %s is gone while etcd runs, so nobody knows what that member holds", restoreMemberJobName(r.hc.Name, rec, missing[0]))}
	}
	file, known, err := r.offered(ctx, restoreName(r.hc.Name, rec)+"-source")
	if err != nil || !known {
		return false, err
	}
	// The same for every member, also for a Job that is made in a later round: nothing in it changes before all are written.
	bump := revisionBump(rec, r.hc.Status.Etcd.RestoredRevision, file.Revision)
	own, err := r.ownImage(ctx)
	if err != nil {
		return false, err
	}
	for _, i := range missing {
		job := restoreMemberJob(r.hc, rec, etcdImage(etcd), own, file.Sum, bump, i, members)
		if err := r.Create(ctx, job); err != nil && !apierrors.IsAlreadyExists(err) {
			return false, err
		}
	}
	return false, nil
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

// removeSource removes what offered the snapshot and the copies of the pull secrets. Jobs that have ended stay a
// day, for who wants to read their logs.
func (r *clusterRun) removeSource(ctx context.Context) error {
	objs := []client.Object{restoreSourceService(r.hc.Name)}
	for _, name := range r.Options.ImagePullSecrets {
		objs = append(objs, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: pullSecretName(r.hc.Name, name), Namespace: r.cpNS()}})
	}
	for _, o := range objs {
		if _, err := deleteAndCheck(ctx, r.Client, o); err != nil {
			return err
		}
	}
	return r.removeRunning(ctx, "-source")
}

// removeRunning removes a Job of the present restore unless it has ended.
func (r *clusterRun) removeRunning(ctx context.Context, suffix string) error {
	job := &batchv1.Job{}
	err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: restoreName(r.hc.Name, r.hc.Status.Etcd.Restore) + suffix}, job)
	if err != nil || snapshotRecord(job).Result != resultRunning {
		return client.IgnoreNotFound(err)
	}
	_, err = deleteAndCheck(ctx, r.Client, job)
	return err
}

// pullSecretName is the copy of one of the controller's pull secrets in a cluster's namespace.
func pullSecretName(cluster, name string) string { return cluster + "-pull-" + name }

// ownImage is Cloister's image for the Jobs of a restore. They run in the cluster's namespace, where the pull
// secrets of the controller are not: they are copied for the time of the restore.
func (r *clusterRun) ownImage(ctx context.Context) (ownImage, error) {
	own := ownImage{Name: r.Options.Image, Policy: r.Options.ImagePullPolicy}
	for _, name := range r.Options.ImagePullSecrets {
		from := &corev1.Secret{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: r.Options.SystemNamespace, Name: name}, from); err != nil {
			return own, fmt.Errorf("read the pull secret %s of Cloister's image in %s: %w", name, r.Options.SystemNamespace, err)
		}
		copied := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: pullSecretName(r.hc.Name, name), Namespace: r.cpNS(), Labels: clusterLabels(r.hc.Name, roleRestore)},
			Type:       from.Type, Data: from.Data,
		}
		if err := apply(ctx, r.Client, copied); err != nil {
			return own, err
		}
		own.Secrets = append(own.Secrets, corev1.LocalObjectReference{Name: copied.Name})
	}
	return own, nil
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
