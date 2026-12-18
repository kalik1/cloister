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

// revisionBump moves the restored revisions past every one that clients have seen: a watch that goes on from a newer
// revision than etcd has would stay silent. It grows faster than any cluster writes, so a second restore is ahead of
// the first one too.
func revisionBump(rec *v1.RestoreRecord) string {
	return strconv.FormatInt(rec.StartedAt.Unix()*1000, 10)
}

func restoreSourceService(cluster string) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: restoreSource(cluster), Namespace: v1.ControlPlaneNamespace(cluster), Labels: clusterLabels(cluster, roleRestoreSource)},
		Spec: corev1.ServiceSpec{
			Selector: roleSelector(cluster, roleRestoreSource).MatchLabels,
			Ports:    []corev1.ServicePort{{Name: "client", Port: 2379, TargetPort: intstr.FromInt32(2379), Protocol: corev1.ProtocolTCP}},
		},
	}
}

// restorePolicies let the members fetch the snapshot, and nothing else.
func restorePolicies(cluster string) []*networkingv1.NetworkPolicy {
	ns := v1.ControlPlaneNamespace(cluster)
	source, members := roleSelector(cluster, roleRestoreSource), roleSelector(cluster, roleRestore)
	return []*networkingv1.NetworkPolicy{
		policy(cluster, ns, "etcd-restore-source", source,
			[]networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{podPeer(members)}, Ports: tcpPorts(2379)}}, nil),
		policy(cluster, ns, "etcd-restore", members, nil,
			[]networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{podPeer(source)}, Ports: tcpPorts(2379)}}),
	}
}

// restoreSourceJob is an etcd of one member that holds the snapshot. Its first container refuses a damaged file.
func restoreSourceJob(hc *v1.HostedCluster, rec *v1.RestoreRecord, image string) *batchv1.Job {
	const peer = "http://127.0.0.1:2380"
	work := corev1.VolumeMount{Name: "work", MountPath: "/work"}
	load := etcdContainer("load", image, []corev1.VolumeMount{work, {Name: "snapshots", MountPath: "/snapshots", ReadOnly: true}},
		"etcdutl", "snapshot", "restore", "/snapshots/"+rec.Snapshot, "--data-dir=/work/data",
		"--name=source", "--initial-cluster=source="+peer, "--initial-advertise-peer-urls="+peer)
	serve := etcdContainer("etcd", image, []corev1.VolumeMount{work, {Name: "server", MountPath: "/etc/etcd/server", ReadOnly: true}},
		"etcd", "--name=source", "--data-dir=/work/data", "--listen-peer-urls="+peer, "--initial-advertise-peer-urls="+peer, "--initial-cluster=source="+peer,
		"--listen-client-urls=https://0.0.0.0:2379", "--advertise-client-urls=https://"+restoreSourceHost(hc.Name)+":2379", "--listen-metrics-urls=http://0.0.0.0:2381",
		"--client-cert-auth=true", "--trusted-ca-file=/etc/etcd/server/ca.crt", "--cert-file=/etc/etcd/server/tls.crt", "--key-file=/etc/etcd/server/tls.key",
		fmt.Sprintf("--quota-backend-bytes=%d", etcdQuota(hc.Spec.Etcd.Size)))
	serve.ReadinessProbe = &corev1.Probe{
		ProbeHandler:  corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/readyz", Port: intstr.FromInt32(2381), Scheme: corev1.URISchemeHTTP}},
		PeriodSeconds: 3, TimeoutSeconds: 5, FailureThreshold: 3, SuccessThreshold: 1,
	}
	return restoreJob(hc, restoreName(hc.Name, rec)+"-source", roleRestoreSource, []corev1.Container{load}, serve,
		corev1.Volume{Name: "snapshots", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: snapshotName(hc.Name)}}},
		secretVolume("server", etcdServerSecret(hc.Name)))
}

// restoreMemberJob replaces the data of one member. Every member gets the same revision and the same list of members.
func restoreMemberJob(hc *v1.HostedCluster, rec *v1.RestoreRecord, image string, member int, members int32) *batchv1.Job {
	work := corev1.VolumeMount{Name: "work", MountPath: "/work"}
	data := corev1.VolumeMount{Name: "data", MountPath: "/var/lib/etcd"}
	name := fmt.Sprintf("%s-%d", etcdName(hc.Name), member)
	fetch := etcdContainer("fetch", image, []corev1.VolumeMount{work, {Name: "client", MountPath: "/etc/etcd/client", ReadOnly: true}},
		"etcdctl", "--endpoints=https://"+restoreSourceHost(hc.Name)+":2379", "--cacert=/etc/etcd/client/ca.crt",
		"--cert=/etc/etcd/client/tls.crt", "--key=/etc/etcd/client/tls.key", "snapshot", "save", "/work/snapshot.db")
	clean := corev1.Container{
		Name: "clean", Image: toolsImage, Command: []string{"rm", "-rf", "/var/lib/etcd/data"},
		Resources: withDefaults(corev1.ResourceRequirements{}, "10m", "16Mi"), SecurityContext: restrictedContainer(), VolumeMounts: []corev1.VolumeMount{data},
	}
	write := etcdContainer("write", image, []corev1.VolumeMount{work, data},
		"etcdutl", "snapshot", "restore", "/work/snapshot.db", "--data-dir=/var/lib/etcd/data",
		"--name="+name, "--initial-cluster="+etcdInitialCluster(hc.Name, members), "--initial-cluster-token="+dataStoreName(hc.Name),
		"--initial-advertise-peer-urls=https://"+etcdMemberHost(hc.Name, member)+":2380",
		"--bump-revision="+revisionBump(rec), "--mark-compacted")
	return restoreJob(hc, fmt.Sprintf("%s-m%d", restoreName(hc.Name, rec), member), roleRestore, []corev1.Container{fetch, clean}, write,
		corev1.Volume{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data-" + name}}},
		secretVolume("client", etcdClientSecret(hc.Name)))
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
