package core

import (
	"fmt"
	"strconv"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/core/transfer"
)

// restorePort is where the snapshot file is offered during a restore.
const restorePort = 8443

// Containers whose words the controller reads.
const (
	containerRevision = "revision"
	containerSum      = "sum"
	containerHashes   = "hashes"
)

// restoreName is the start of the names of everything that one restore makes.
func restoreName(cluster string, rec *v1.RestoreRecord) string {
	return cluster + "-restore-" + strconv.FormatInt(rec.StartedAt.Unix(), 36)
}

func restoreSource(cluster string) string { return cluster + "-restore-source" }

// restoreSourceHost is a name in etcd's server certificate.
func restoreSourceHost(cluster string) string {
	return restoreSource(cluster) + "." + v1.ControlPlaneNamespace(cluster) + ".svc"
}

// revisionBump is how far the revisions of a snapshot are moved up. Clients must never be given a revision below one
// they have seen: a watch that goes on from a newer revision than etcd has would stay silent.
//
// step is a thousand for every second since 1970, far more than a cluster writes in its life. A snapshot plus step is
// above everything that followed the snapshot, as long as no restore came in between. A restore did the same before,
// though: restored is the revision etcd had after the last one, and 0 for a cluster that never had one. A snapshot
// from before it is first lifted to restored. One from after it holds that already, which is why its own revision
// is asked for: lifted by restored + step whatever it holds, the revision would double with every restore of a new
// snapshot, and 63 bits end after some twenty.
func revisionBump(rec *v1.RestoreRecord, restored, snapshot int64) int64 {
	step := rec.StartedAt.Unix() * 1000
	return max(restored-snapshot, 0) + step
}

func restoreSourceService(cluster string) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: restoreSource(cluster), Namespace: v1.ControlPlaneNamespace(cluster), Labels: clusterLabels(cluster, roleRestoreSource)},
		Spec: corev1.ServiceSpec{
			Selector: roleSelector(cluster, roleRestoreSource).MatchLabels,
			Ports:    []corev1.ServicePort{{Name: "snapshot", Port: restorePort, TargetPort: intstr.FromInt32(restorePort), Protocol: corev1.ProtocolTCP}},
		},
	}
}

// restorePolicies let the members fetch the snapshot, and the check after it ask every member. Nothing else.
func restorePolicies(cluster string) []*networkingv1.NetworkPolicy {
	ns := v1.ControlPlaneNamespace(cluster)
	source, members := roleSelector(cluster, roleRestoreSource), roleSelector(cluster, roleRestore)
	return []*networkingv1.NetworkPolicy{
		policy(cluster, ns, "etcd-restore-source", source,
			[]networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{podPeer(members)}, Ports: tcpPorts(restorePort)}}, nil),
		policy(cluster, ns, "etcd-restore", members, nil,
			[]networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{podPeer(source)}, Ports: tcpPorts(restorePort)}}),
		policy(cluster, ns, "etcd-restore-verify", roleSelector(cluster, roleRestoreVerify), nil,
			[]networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{podPeer(roleSelector(cluster, roleEtcd))}, Ports: tcpPorts(2379)}}),
	}
}

// ownImage is Cloister's image with the pull settings of the controller itself.
type ownImage struct {
	Name    string
	Policy  corev1.PullPolicy
	Secrets []corev1.LocalObjectReference
}

// container runs "cloister snapshot ..." of the image: it has no shell, and needs none.
func (o ownImage) container(name string, mounts []corev1.VolumeMount, args ...string) corev1.Container {
	return corev1.Container{
		Name: name, Image: o.Name, ImagePullPolicy: o.Policy, Args: append([]string{"snapshot"}, args...), VolumeMounts: mounts,
		Resources: withDefaults(corev1.ResourceRequirements{}, "50m", "64Mi"), SecurityContext: restrictedContainer(),
	}
}

// restoreSourceJob offers the snapshot file to the members, as it is on the volume: every member must start from
// the same bytes. Before that, etcd's own tool refuses a damaged file and says which revision the file holds, and the
// checksum the members will ask for is written where the controller reads it.
func restoreSourceJob(hc *v1.HostedCluster, rec *v1.RestoreRecord, etcdImage string, own ownImage) *batchv1.Job {
	const file = "/snapshots/"
	work := corev1.VolumeMount{Name: "work", MountPath: "/work"}
	snapshots := corev1.VolumeMount{Name: "snapshots", MountPath: "/snapshots", ReadOnly: true}
	check := etcdContainer("check", etcdImage, []corev1.VolumeMount{work, snapshots},
		"etcdutl", "snapshot", "restore", file+rec.Snapshot, "--data-dir=/work/check")
	// Its answer is read by readRevision.
	revision := etcdContainer(containerRevision, etcdImage, []corev1.VolumeMount{snapshots},
		"etcdutl", "snapshot", "status", file+rec.Snapshot, "--write-out=json")
	sum := own.container(containerSum, []corev1.VolumeMount{snapshots}, "sum", "--file="+file+rec.Snapshot, "--result="+corev1.TerminationMessagePathDefault)
	serve := own.container("serve", []corev1.VolumeMount{snapshots, {Name: "server", MountPath: "/etc/etcd/server", ReadOnly: true}},
		"serve", "--file="+file+rec.Snapshot, fmt.Sprintf("--listen=:%d", restorePort),
		"--ca=/etc/etcd/server/ca.crt", "--cert=/etc/etcd/server/tls.crt", "--key=/etc/etcd/server/tls.key")
	serve.Ports = []corev1.ContainerPort{{Name: "snapshot", ContainerPort: restorePort, Protocol: corev1.ProtocolTCP}}
	// Only that the port is open: a request needs a certificate, which the kubelet has not.
	serve.ReadinessProbe = &corev1.Probe{
		ProbeHandler:  corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(restorePort)}},
		PeriodSeconds: 3, TimeoutSeconds: 5, FailureThreshold: 3, SuccessThreshold: 1,
	}
	job := restoreJob(hc, restoreName(hc.Name, rec)+"-source", roleRestoreSource, []corev1.Container{check, revision, sum}, serve,
		corev1.Volume{Name: "snapshots", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: snapshotName(hc.Name)}}},
		secretVolume("server", etcdServerSecret(hc.Name)))
	job.Spec.Template.Spec.ImagePullSecrets = own.Secrets
	return job
}

func restoreMemberJobName(cluster string, rec *v1.RestoreRecord, member int) string {
	return fmt.Sprintf("%s-m%d", restoreName(cluster, rec), member)
}

// restoreMemberJob replaces the data of one member. Every member gets the same file (the checksum says so), the same
// revision (bump is what revisionBump says) and the same list of members. The old data goes only after the file has arrived whole. The token is new
// with every restore: members of this one can never join what is left of an earlier state.
func restoreMemberJob(hc *v1.HostedCluster, rec *v1.RestoreRecord, etcdImage string, own ownImage, sum string, bump int64, member int, members int32) *batchv1.Job {
	work := corev1.VolumeMount{Name: "work", MountPath: "/work"}
	data := corev1.VolumeMount{Name: "data", MountPath: "/var/lib/etcd"}
	name := fmt.Sprintf("%s-%d", etcdName(hc.Name), member)
	fetch := own.container("fetch", []corev1.VolumeMount{work, {Name: "client", MountPath: "/etc/etcd/client", ReadOnly: true}},
		"fetch", fmt.Sprintf("--url=https://%s:%d%s", restoreSourceHost(hc.Name), restorePort, transfer.Path), "--file=/work/snapshot.db", "--sha256="+sum,
		"--ca=/etc/etcd/client/ca.crt", "--cert=/etc/etcd/client/tls.crt", "--key=/etc/etcd/client/tls.key")
	clean := corev1.Container{
		Name: "clean", Image: toolsImage, Command: []string{"rm", "-rf", "/var/lib/etcd/data"},
		Resources: withDefaults(corev1.ResourceRequirements{}, "10m", "16Mi"), SecurityContext: restrictedContainer(), VolumeMounts: []corev1.VolumeMount{data},
	}
	write := etcdContainer("write", etcdImage, []corev1.VolumeMount{work, data},
		"etcdutl", "snapshot", "restore", "/work/snapshot.db", "--data-dir=/var/lib/etcd/data",
		"--name="+name, "--initial-cluster="+etcdInitialCluster(hc.Name, members), "--initial-cluster-token="+restoreName(hc.Name, rec),
		"--initial-advertise-peer-urls=https://"+etcdMemberHost(hc.Name, member)+":2380",
		"--bump-revision="+strconv.FormatInt(bump, 10), "--mark-compacted")
	job := restoreJob(hc, restoreMemberJobName(hc.Name, rec, member), roleRestore, []corev1.Container{fetch, clean}, write,
		corev1.Volume{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data-" + name}}},
		secretVolume("client", etcdClientSecret(hc.Name)))
	job.Spec.Template.Spec.ImagePullSecrets = own.Secrets
	return job
}

// restoreVerifyJob asks every member for the hash of what it holds. Its answer is read by compareHashes.
func restoreVerifyJob(hc *v1.HostedCluster, rec *v1.RestoreRecord, etcdImage string, members int32) *batchv1.Job {
	var endpoints []string
	for i := range int(members) {
		endpoints = append(endpoints, "https://"+etcdMemberHost(hc.Name, i)+":2379")
	}
	ask := etcdContainer(containerHashes, etcdImage, []corev1.VolumeMount{{Name: "client", MountPath: "/etc/etcd/client", ReadOnly: true}},
		"etcdctl", "--endpoints="+strings.Join(endpoints, ","), "--cacert=/etc/etcd/client/ca.crt", "--cert=/etc/etcd/client/tls.crt", "--key=/etc/etcd/client/tls.key",
		"--command-timeout=30s", "endpoint", "hashkv", "--write-out=json")
	return restoreJob(hc, restoreName(hc.Name, rec)+"-verify", roleRestoreVerify, nil, ask, secretVolume("client", etcdClientSecret(hc.Name)))
}

func etcdContainer(name, image string, mounts []corev1.VolumeMount, command ...string) corev1.Container {
	return corev1.Container{
		Name: name, Image: image, Command: command, VolumeMounts: mounts,
		Resources: withDefaults(corev1.ResourceRequirements{}, "100m", "128Mi"), SecurityContext: restrictedContainer(),
	}
}

func restoreJob(hc *v1.HostedCluster, name, role string, before []corev1.Container, main corev1.Container, volumes ...corev1.Volume) *batchv1.Job {
	labels := clusterLabels(hc.Name, role)
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: v1.ControlPlaneNamespace(hc.Name), Labels: labels},
		Spec: batchv1.JobSpec{
			BackoffLimit: ptrTo(int32(2)), TTLSecondsAfterFinished: ptrTo(int32(24 * 3600)),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					RestartPolicy: corev1.RestartPolicyNever, SecurityContext: restrictedPod(),
					AutomountServiceAccountToken: ptrTo(false), EnableServiceLinks: ptrTo(false),
					NodeSelector: hc.Spec.ControlPlane.NodeSelector, Tolerations: hc.Spec.ControlPlane.Tolerations,
					InitContainers: before, Containers: []corev1.Container{main},
					Volumes: append([]corev1.Volume{{Name: "work", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}, volumes...),
				},
			},
		},
	}
}

// etcdInitialCluster lists the members the way etcd wants them.
func etcdInitialCluster(cluster string, members int32) string {
	var out []string
	for i := range int(members) {
		out = append(out, fmt.Sprintf("%s-%d=https://%s:2380", etcdName(cluster), i, etcdMemberHost(cluster, i)))
	}
	return strings.Join(out, ",")
}
