package infra

import (
	"strconv"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/kalik1/cloister/operator/internal/cloudconfig"
)

// nodeCapabilities are what a node needs, and they count only inside its user namespace: towards the host the pod
// has none. SYS_ADMIN mounts containers, NET_ADMIN makes their network, SYS_PTRACE lets containerd and the kubelet
// look at containers of other users. The rest is what containerd gives any container by default: a node cannot hand
// on what it does not have.
var nodeCapabilities = []corev1.Capability{
	"SYS_ADMIN", "NET_ADMIN", "SYS_PTRACE",
	"AUDIT_WRITE", "CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "KILL", "MKNOD", "NET_BIND_SERVICE", "NET_RAW",
	"SETFCAP", "SETGID", "SETPCAP", "SETUID", "SYS_CHROOT",
}

// nodeSELinuxType is made for a container that runs containers. The host gives every pod its own categories, so one
// node cannot touch the files or processes of another.
const nodeSELinuxType = "container_engine_t"

const stateVolume = "state"

// buildPod is a node that is a pod. docs/node-pods.md explains each setting; pod_isolation_test.go fails when one
// that holds the node in is taken away.
func buildPod(m Machine, p podParameters) (*corev1.Pod, error) {
	image := p.Image
	if image == "" {
		var err error
		if image, err = nodeImageFor(m.KubernetesVersion); err != nil {
			return nil, err
		}
	}
	labels := nodeLabels(m, roleNodePod)
	state := corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: ptr.To(p.disk)}}
	if p.StorageClassName != "" {
		state = corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: m.Name}}
	}
	pod := &corev1.Pod{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{Name: m.Name, Namespace: m.NodesNamespace, Labels: labels},
		Spec: corev1.PodSpec{
			Hostname:                      m.Name,
			HostUsers:                     ptr.To(false),
			AutomountServiceAccountToken:  ptr.To(false),
			EnableServiceLinks:            ptr.To(false),
			RestartPolicy:                 corev1.RestartPolicyAlways,
			TerminationGracePeriodSeconds: ptr.To[int64](30),
			SecurityContext: &corev1.PodSecurityContext{
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
				SELinuxOptions: &corev1.SELinuxOptions{Type: nodeSELinuxType},
			},
			TopologySpreadConstraints: []corev1.TopologySpreadConstraint{{
				MaxSkew: 1, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: corev1.ScheduleAnyway,
				LabelSelector: &metav1.LabelSelector{MatchLabels: poolSelector(m)},
			}},
			InitContainers: []corev1.Container{seedContainer(image, p)},
			Containers:     []corev1.Container{nodeContainer(image, p)},
			Volumes: []corev1.Volume{
				{Name: stateVolume, VolumeSource: state},
				{Name: "bootstrap", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
					SecretName: secretName(m), DefaultMode: ptr.To[int32](0o500),
					Items: []corev1.KeyToPath{
						{Key: "init", Path: "sbin/init"},
						{Key: "unit", Path: cloudconfig.UnitName},
						{Key: "bootstrap.sh", Path: "bootstrap.sh"},
					},
				}}},
			},
		},
	}
	if p.RuntimeClassName != "" {
		pod.Spec.RuntimeClassName = ptr.To(p.RuntimeClassName)
	}
	return pod, nil
}

func seedContainer(image string, p podParameters) corev1.Container {
	return corev1.Container{
		Name: "seed", Image: image, Command: []string{"/bin/bash", "-o", "pipefail", "-c", podSeed},
		SecurityContext: &corev1.SecurityContext{Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{"ALL"}, Add: []corev1.Capability{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID"},
		}, AllowPrivilegeEscalation: ptr.To(false)},
		Resources:    nodeResources(p),
		VolumeMounts: []corev1.VolumeMount{{Name: stateVolume, MountPath: "/state"}},
	}
}

func nodeContainer(image string, p podParameters) corev1.Container {
	return corev1.Container{
		Name: "node", Image: image, Command: []string{"/cloister/sbin/init"},
		// systemd writes its console to the terminal: this is what fills the pod's log.
		TTY: true,
		Env: []corev1.EnvVar{{Name: "CLOISTER_DISK_BYTES", Value: strconv.FormatInt(p.disk.Value(), 10)}},
		SecurityContext: &corev1.SecurityContext{
			Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}, Add: nodeCapabilities},
			// The kernel lets a container mount its own /proc only if the one it has hides nothing. In a user
			// namespace the files that matter stay closed: they belong to the host's root.
			ProcMount: ptr.To(corev1.UnmaskedProcMount),
		},
		Resources: nodeResources(p),
		VolumeMounts: []corev1.VolumeMount{
			{Name: stateVolume, MountPath: "/var", SubPath: "var"},
			{Name: stateVolume, MountPath: "/etc/kubernetes", SubPath: "etc-kubernetes"},
			{Name: "bootstrap", MountPath: "/cloister", ReadOnly: true},
		},
	}
}

// nodeResources are guaranteed (requests = limits in every container): a node that promises them to its pods must
// have them, and the host evicts it last.
func nodeResources(p podParameters) corev1.ResourceRequirements {
	size := corev1.ResourceList{corev1.ResourceCPU: p.cpu, corev1.ResourceMemory: p.memory}
	return corev1.ResourceRequirements{Requests: size, Limits: size}
}

// poolSelector selects the nodes of one pool.
func poolSelector(m Machine) map[string]string {
	all := nodeLabels(m, "")
	out := map[string]string{}
	for _, k := range poolKeys {
		out[k] = all[k]
	}
	return out
}

func buildClaim(m Machine, p podParameters) *corev1.PersistentVolumeClaim {
	return &corev1.PersistentVolumeClaim{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"},
		ObjectMeta: metav1.ObjectMeta{Name: m.Name, Namespace: m.NodesNamespace, Labels: nodeLabels(m, roleNodePod)},
		Spec: corev1.PersistentVolumeClaimSpec{
			StorageClassName: ptr.To(p.StorageClassName),
			AccessModes:      []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources:        corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: p.disk}},
		},
	}
}
