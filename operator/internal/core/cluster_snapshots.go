package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// toolsImage has the shell that the etcd image lacks: it names the finished snapshots and removes old ones.
const toolsImage = "docker.io/library/busybox:1.37.0"

// rotateScript gives the checked snapshot its name, then keeps the newest ones. Of unfinished files it removes only
// those that no Job can still be writing: a snapshot asked for by hand may run beside the scheduled one.
const rotateScript = `set -eu
cd /snapshots
mv ".partial-$JOB.db" "etcd-$(date -u +%Y%m%dT%H%M%SZ).db"
sync
find . -name '.partial-*' -mmin +60 -delete
ls -1 etcd-*.db | sort -r | tail -n "+$((KEEP + 1))" | while read -r old; do rm -f -- "$old"; done
ls -l
`

// applySnapshots keeps the CronJob and its volume, starts a snapshot that was asked for, and reports the last one.
func (r *clusterRun) applySnapshots(ctx context.Context) error {
	s := r.hc.Spec.Etcd.Snapshots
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
	job := snapshotJob(r.hc, rel.Etcd)
	if s.Enabled {
		cron := &batchv1.CronJob{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.cpNS(), Labels: clusterLabels(r.hc.Name, roleSnapshot)},
			Spec: batchv1.CronJobSpec{
				Schedule: s.Schedule, TimeZone: ptrTo("Etc/UTC"), ConcurrencyPolicy: batchv1.ForbidConcurrent,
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
	s := r.hc.Spec.Etcd.Snapshots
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

func snapshotJob(hc *v1.HostedCluster, etcdTag string) batchv1.JobSpec {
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
					etcd("save", "etcdctl", "--endpoints=https://"+etcdEndpoints(hc.Name, 1)[0], "--cacert=/etc/etcd/client/ca.crt",
						"--cert=/etc/etcd/client/tls.crt", "--key=/etc/etcd/client/tls.key", "snapshot", "save", "/snapshots/.partial-$(JOB).db"),
					etcd("check", "etcdutl", "snapshot", "status", "/snapshots/.partial-$(JOB).db"),
				},
				Containers: []corev1.Container{{
					Name: "rotate", Image: toolsImage, Command: []string{"sh", "-c", rotateScript},
					Env:             []corev1.EnvVar{jobName, {Name: "KEEP", Value: strconv.Itoa(int(hc.Spec.Etcd.Snapshots.Keep))}},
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
	r.condition(v1.ConditionBackupReady, rec.Result != "Failed", rec.Result, "%s", firstOf(rec.Message, fmt.Sprintf("The last snapshot: %s", rec.Result)))
	if rec.Result == "Running" {
		r.waiting = true
	}
	if rec.Result == "Failed" && (before == nil || before.Result != "Failed") {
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
	rec := v1.SnapshotRecord{Time: j.CreationTimestamp, Result: "Running"}
	for _, c := range j.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			rec.Result, rec.Time = "Succeeded", c.LastTransitionTime
		case batchv1.JobFailed:
			rec.Result, rec.Time = "Failed", c.LastTransitionTime
			rec.Message = fmt.Sprintf("The snapshot Job %s failed: %s", j.Name, c.Message)
		}
	}
	return rec
}
