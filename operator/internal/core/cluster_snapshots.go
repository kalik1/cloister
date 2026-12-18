package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// beforeRestore starts the name of the snapshots that a restore takes first. They do not count as scheduled ones.
const beforeRestore = "before-restore"

// toolsImage has the shell that the etcd image lacks: it names the finished snapshots and removes old ones.
const toolsImage = "docker.io/library/busybox:1.37.0"

// rotateScript gives the checked snapshot its name, then keeps the newest ones. Of unfinished files it removes only
// those that no Job can still be writing: a snapshot asked for by hand may run beside the scheduled one. Its last words
// are the list of files, which readSnapshotList puts in the status.
const rotateScript = `set -eu
cd /snapshots
mv ".partial-$JOB.db" "$PREFIX-$(date -u +%Y%m%dT%H%M%SZ).db"
sync
find . -name '.partial-*' -mmin +60 -delete
prune() {
  find . -maxdepth 1 -name "$1-*.db" | sort -r | tail -n "+$(($2 + 1))" | while read -r old; do
    if [ "$old" != "./$PROTECT" ]; then rm -f -- "$old"; fi
  done
}
prune etcd "$KEEP"
prune before-restore 3
stat -c '%n %s' -- *.db | tee /dev/termination-log
`

// snapshotSpec is what the cluster asks for, with the values the API would fill in. The API fills them in only
// when spec.etcd.snapshots is there at all. Without them, a snapshot asked for by hand on a cluster that never had
// that part would get a volume of no size, and its rotation would keep no file.
func snapshotSpec(hc *v1.HostedCluster) v1.SnapshotSpec {
	s := hc.Spec.Etcd.Snapshots
	if s.Schedule == "" {
		s.Schedule = "0 */6 * * *"
	}
	if s.Keep < 1 {
		s.Keep = 8
	}
	if s.Size.IsZero() {
		s.Size = resource.MustParse("5Gi")
	}
	return s
}

// applySnapshots keeps the CronJob and its volume, starts a snapshot that was asked for, and reports the last one.
func (r *clusterRun) applySnapshots(ctx context.Context) error {
	s := snapshotSpec(r.hc)
	name := snapshotName(r.hc.Name)
	ask := r.hc.Annotations[v1.AnnotationSnapshotNow]
	if !s.Enabled {
		// The volume stays, with the snapshots on it, until the cluster goes.
		if _, err := deleteAndCheck(ctx, r.Client, &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.cpNS()}}); err != nil {
			return err
		}
	}
	if !s.Enabled && ask == "" {
		r.condition(v1.ConditionBackupReady, false, "TurnedOff", "Snapshots of etcd are off")
		return nil
	}
	if err := r.applySnapshotVolume(ctx, name); err != nil {
		return err
	}
	rel, err := releaseFor(r.version())
	if err != nil {
		return err
	}
	member, err := r.snapshotMember(ctx)
	if err != nil {
		return err
	}
	job := snapshotJob(r.hc, rel.Etcd, member, "etcd", "")
	if s.Enabled {
		cron := &batchv1.CronJob{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.cpNS(), Labels: clusterLabels(r.hc.Name, roleSnapshot)},
			Spec: batchv1.CronJobSpec{
				Schedule: s.Schedule, TimeZone: ptrTo("Etc/UTC"), ConcurrencyPolicy: batchv1.ForbidConcurrent, Suspend: ptrTo(false),
				StartingDeadlineSeconds: ptrTo(int64(600)), SuccessfulJobsHistoryLimit: ptrTo(int32(1)), FailedJobsHistoryLimit: ptrTo(int32(1)),
				JobTemplate: batchv1.JobTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: clusterLabels(r.hc.Name, roleSnapshot)}, Spec: job},
			},
		}
		if err := apply(ctx, r.Client, cron); err != nil {
			return &specError{Field: "etcd.snapshots", Text: err.Error()}
		}
	}
	if ask != "" {
		if err := r.snapshotNow(ctx, job, ask); err != nil {
			return err
		}
	}
	return r.snapshotStatus(ctx)
}

func (r *clusterRun) applySnapshotVolume(ctx context.Context, name string) error {
	pvc := &corev1.PersistentVolumeClaim{}
	err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: name}, pvc)
	if err == nil || !absent(err) {
		return err // its size and class stay as they were made
	}
	s := snapshotSpec(r.hc)
	pvc = &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.cpNS(), Labels: clusterLabels(r.hc.Name, roleSnapshot)},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: s.Size}},
		},
	}
	if sc := firstOf(s.StorageClassName, r.hc.Spec.Etcd.StorageClassName, r.cfg.Spec.Defaults.StorageClassName); sc != "" {
		pvc.Spec.StorageClassName = &sc
	}
	return apply(ctx, r.Client, pvc)
}

// annotationSnapshotDone, on the volume, is the last request that was answered. The Job itself is removed later, and
// must not start again then.
const annotationSnapshotDone = "cloister.magesgate.com/snapshot-done"

// snapshotNow starts one Job per value of the annotation: its name comes from the value.
func (r *clusterRun) snapshotNow(ctx context.Context, spec batchv1.JobSpec, ask string) error {
	sum := sha256.Sum256([]byte(ask))
	id := hex.EncodeToString(sum[:5])
	pvc := &corev1.PersistentVolumeClaim{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: snapshotName(r.hc.Name)}, pvc); err != nil {
		return err
	}
	if pvc.Annotations[annotationSnapshotDone] == id {
		return nil
	}
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name: snapshotName(r.hc.Name) + "-" + id, Namespace: r.cpNS(), Labels: clusterLabels(r.hc.Name, roleSnapshot),
	}, Spec: spec}
	if err := r.Create(ctx, job); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	r.waiting = true
	r.event(corev1.EventTypeNormal, "SnapshotStarted", "Snapshot", "Started a snapshot of etcd")
	old := pvc.DeepCopy()
	metav1.SetMetaDataAnnotation(&pvc.ObjectMeta, annotationSnapshotDone, id)
	return r.Patch(ctx, pvc, client.MergeFrom(old))
}

// snapshotMember is the etcd member that a snapshot is asked of: the first whose pod is ready. etcdctl takes one
// address for a snapshot, and with a fixed one a member that is down would end every snapshot, and the saving before a
// restore, while the others serve. The schedule's Job follows: this runs whenever etcd's pods change.
func (r *clusterRun) snapshotMember(ctx context.Context) (int, error) {
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(r.cpNS()), client.MatchingLabels(clusterLabels(r.hc.Name, roleEtcd))); err != nil {
		return 0, err
	}
	ready := map[string]bool{}
	for _, p := range pods.Items {
		for _, c := range p.Status.Conditions {
			if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue && p.DeletionTimestamp == nil {
				ready[p.Name] = true
			}
		}
	}
	for i := range int(r.hc.Spec.Etcd.Replicas) {
		if ready[fmt.Sprintf("%s-%d", etcdName(r.hc.Name), i)] {
			return i, nil
		}
	}
	// None answers: the Job will say so.
	return 0, nil
}

// snapshotJob takes one snapshot from the given etcd member, named after prefix. protect is a file that the rotation
// must not remove.
func snapshotJob(hc *v1.HostedCluster, etcdTag string, member int, prefix, protect string) batchv1.JobSpec {
	mounts := []corev1.VolumeMount{{Name: "snapshots", MountPath: "/snapshots"}, {Name: "client", MountPath: "/etc/etcd/client", ReadOnly: true}}
	jobName := corev1.EnvVar{Name: "JOB", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.labels['batch.kubernetes.io/job-name']"}}}
	etcd := func(name string, command ...string) corev1.Container {
		return corev1.Container{
			Name: name, Image: "registry.k8s.io/etcd:" + etcdTag, Command: command, Env: []corev1.EnvVar{jobName},
			Resources: withDefaults(corev1.ResourceRequirements{}, "50m", "64Mi"), SecurityContext: restrictedContainer(), VolumeMounts: mounts,
		}
	}
	return batchv1.JobSpec{
		BackoffLimit: ptrTo(int32(2)), ActiveDeadlineSeconds: ptrTo(int64(1800)),
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: clusterLabels(hc.Name, roleSnapshot)},
			Spec: corev1.PodSpec{
				RestartPolicy: corev1.RestartPolicyNever, SecurityContext: restrictedPod(),
				AutomountServiceAccountToken: ptrTo(false), EnableServiceLinks: ptrTo(false),
				NodeSelector: hc.Spec.ControlPlane.NodeSelector, Tolerations: hc.Spec.ControlPlane.Tolerations,
				InitContainers: []corev1.Container{
					etcd("save", "etcdctl", "--endpoints=https://"+etcdMemberHost(hc.Name, member)+":2379", "--cacert=/etc/etcd/client/ca.crt",
						"--cert=/etc/etcd/client/tls.crt", "--key=/etc/etcd/client/tls.key", "snapshot", "save", "/snapshots/.partial-$(JOB).db"),
					etcd("check", "etcdutl", "snapshot", "status", "/snapshots/.partial-$(JOB).db"),
				},
				Containers: []corev1.Container{{
					Name: "rotate", Image: toolsImage, Command: []string{"sh", "-c", rotateScript},
					Env: []corev1.EnvVar{jobName, {Name: "KEEP", Value: strconv.Itoa(int(snapshotSpec(hc).Keep))},
						{Name: "PREFIX", Value: prefix}, {Name: "PROTECT", Value: protect}},
					Resources:       withDefaults(corev1.ResourceRequirements{}, "10m", "16Mi"),
					SecurityContext: restrictedContainer(), VolumeMounts: mounts[:1],
				}},
				Volumes: []corev1.Volume{
					{Name: "snapshots", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: snapshotName(hc.Name)}}},
					secretVolume("client", etcdClientSecret(hc.Name)),
				},
			},
		},
	}
}

// snapshotStatus reports the newest Job, and removes those asked for by hand that are older than it.
func (r *clusterRun) snapshotStatus(ctx context.Context) error {
	l := &batchv1.JobList{}
	if err := r.List(ctx, l, client.InNamespace(r.cpNS()), client.MatchingLabels(clusterLabels(r.hc.Name, roleSnapshot))); err != nil {
		return err
	}
	if len(l.Items) == 0 {
		r.condition(v1.ConditionBackupReady, r.hc.Status.Etcd.LastSnapshot != nil, "Scheduled", "No snapshot was taken yet")
		return nil
	}
	slices.SortFunc(l.Items, func(a, b batchv1.Job) int { return b.CreationTimestamp.Compare(a.CreationTimestamp.Time) })
	rec := snapshotRecord(&l.Items[0])
	before := r.hc.Status.Etcd.LastSnapshot
	r.hc.Status.Etcd.LastSnapshot = &rec
	r.condition(v1.ConditionBackupReady, rec.Result != resultFailed, rec.Result, "%s", firstOf(rec.Message, fmt.Sprintf("The last snapshot: %s", rec.Result)))
	if rec.Result == resultRunning {
		r.waiting = true
	}
	if rec.Result == resultSucceeded && (before == nil || !before.Time.Equal(&rec.Time) || len(r.hc.Status.Etcd.Snapshots) == 0) {
		if err := r.readSnapshotList(ctx, l.Items[0].Name); err != nil {
			return err
		}
	}
	if rec.Result == resultFailed && (before == nil || before.Result != resultFailed) {
		r.event(corev1.EventTypeWarning, "SnapshotFailed", "Snapshot", "%s", rec.Message)
	}
	for i := range l.Items[1:] {
		j := &l.Items[i+1]
		if metav1.GetControllerOf(j) == nil && j.Status.Active == 0 {
			if err := r.Delete(ctx, j, client.PropagationPolicy("Background")); client.IgnoreNotFound(err) != nil {
				return err
			}
		}
	}
	return nil
}

func snapshotRecord(j *batchv1.Job) v1.SnapshotRecord {
	rec := v1.SnapshotRecord{Time: j.CreationTimestamp, Result: resultRunning}
	for _, c := range j.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			rec.Result, rec.Time = resultSucceeded, c.LastTransitionTime
		case batchv1.JobFailed:
			rec.Result, rec.Time = resultFailed, c.LastTransitionTime
			rec.Message = fmt.Sprintf("The Job %s failed: %s", j.Name, c.Message)
		}
	}
	return rec
}

// readSnapshotList takes the list of files from the last words of a snapshot Job.
func (r *clusterRun) readSnapshotList(ctx context.Context, job string) error {
	l := &corev1.PodList{}
	if err := r.List(ctx, l, client.InNamespace(r.cpNS()), client.MatchingLabels{batchv1.JobNameLabel: job}); err != nil {
		return err
	}
	for _, p := range l.Items {
		for _, c := range p.Status.ContainerStatuses {
			if t := c.State.Terminated; t != nil && t.ExitCode == 0 && t.Message != "" {
				r.hc.Status.Etcd.Snapshots = parseSnapshotList(t.Message)
				return nil
			}
		}
	}
	return nil
}

// parseSnapshotList reads lines of a name and a size, and puts the newest first.
func parseSnapshotList(text string) []v1.SnapshotFile {
	var out []v1.SnapshotFile
	for line := range strings.Lines(text) {
		words := strings.Fields(line)
		if len(words) != 2 {
			continue
		}
		parts := snapshotFile.FindStringSubmatch(words[0])
		size, err := strconv.ParseInt(words[1], 10, 64)
		if parts == nil || err != nil {
			continue
		}
		taken, err := time.Parse("20060102T150405Z", parts[2])
		if err != nil {
			continue
		}
		out = append(out, v1.SnapshotFile{Name: words[0], Time: metav1.NewTime(taken), SizeBytes: size})
	}
	slices.SortFunc(out, func(a, b v1.SnapshotFile) int { return b.Time.Compare(a.Time.Time) })
	return out
}
