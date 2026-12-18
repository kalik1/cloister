package core

import (
	"context"
	"crypto/x509"
	"fmt"
	"strconv"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// maxEtcdMembers is how many member names the certificates carry, whatever the number of members.
const maxEtcdMembers = 5

func etcdCASecret(cluster string) string     { return etcdName(cluster) + "-ca" }
func etcdServerSecret(cluster string) string { return etcdName(cluster) + "-server" }
func etcdPeerSecret(cluster string) string   { return etcdName(cluster) + "-peer" }
func etcdClientSecret(cluster string) string { return etcdName(cluster) + "-client" }

// etcdMemberHost is the name of a member. Without the cluster's domain, which is not cluster.local everywhere: the
// resolver adds it.
func etcdMemberHost(cluster string, n int) string {
	return fmt.Sprintf("%s-%d.%s.%s.svc", etcdName(cluster), n, etcdName(cluster), v1.ControlPlaneNamespace(cluster))
}

func etcdEndpoints(cluster string, replicas int32) []string {
	var out []string
	for i := range int(replicas) {
		out = append(out, etcdMemberHost(cluster, i)+":2379")
	}
	return out
}

// applyEtcd makes the cluster's etcd and tells Kamaji about it. It says whether etcd can serve.
func (r *clusterRun) applyEtcd(ctx context.Context) (ready bool, err error) {
	if err := r.applyEtcdCertificates(ctx); err != nil {
		return false, err
	}
	rel, err := releaseFor(r.version())
	if err != nil {
		return false, err
	}
	have := &appsv1.StatefulSet{}
	err = r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: etcdName(r.hc.Name)}, have)
	if err != nil && !absent(err) {
		return false, err
	}
	replicas := r.hc.Spec.Etcd.Replicas
	if made := etcdMembers(have); err == nil && made != replicas {
		// A new member must be announced to the others first; changing the count alone breaks the quorum.
		return false, &specError{Field: "etcd.replicas", Text: fmt.Sprintf("etcd was made with %d members and their number cannot change: set it back", made)}
	}
	objs := []client.Object{etcdService(r.hc.Name), etcdStatefulSet(r.hc, rel.Etcd, r.etcdStorageClass(have), have)}
	if replicas > 1 {
		objs = append(objs, disruptionBudget(r.hc.Name, r.cpNS(), etcdName(r.hc.Name), roleSelector(r.hc.Name, roleEtcd)))
	}
	objs = append(objs, dataStore(r.hc.Name, replicas))
	if err := apply(ctx, r.Client, objs...); err != nil {
		return false, err
	}
	r.hc.Status.Etcd.Desired, r.hc.Status.Etcd.Ready = replicas, have.Status.ReadyReplicas
	return have.Status.ReadyReplicas > replicas/2, nil
}

// etcdStorageClass is the class of the members' volumes. Once made it stays: a StatefulSet cannot change it.
func (r *clusterRun) etcdStorageClass(have *appsv1.StatefulSet) string {
	if len(have.Spec.VolumeClaimTemplates) > 0 {
		if sc := have.Spec.VolumeClaimTemplates[0].Spec.StorageClassName; sc != nil {
			return *sc
		}
		return ""
	}
	return firstOf(r.hc.Spec.Etcd.StorageClassName, r.cfg.Spec.Defaults.StorageClassName)
}

// applyEtcdCertificates makes and renews the CA and the certificates of servers, peers and clients. etcd reads the
// files again at every connection, so a renewal needs no restart.
func (r *clusterRun) applyEtcdCertificates(ctx context.Context) error {
	name, now := r.hc.Name, time.Now()
	ca, _, err := r.storedPair(ctx, etcdCASecret(name))
	if err != nil {
		return err
	}
	ca, changed, err := ensureCA(ca, "cloister-etcd-"+name, now)
	if err != nil {
		return fmt.Errorf("etcd certificates: %w", err)
	}
	if changed {
		if err := r.storePair(ctx, etcdCASecret(name), ca, ca.Cert); err != nil {
			return err
		}
		r.event(corev1.EventTypeNormal, "EtcdCAIssued", "Issue", "Made or renewed the CA of the cluster's etcd")
	}
	server := []string{"localhost", restoreSourceHost(name)}
	for i := range maxEtcdMembers {
		server = append(server, etcdMemberHost(name, i))
	}
	both := []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
	for secret, spec := range map[string]leafSpec{
		etcdServerSecret(name): {CommonName: etcdName(name), DNSNames: server, Usages: both},
		etcdPeerSecret(name):   {CommonName: etcdName(name) + "-peer", DNSNames: server[2:], Usages: both},
		// Kamaji makes a user per control plane with this one: it must be root.
		etcdClientSecret(name): {CommonName: "root", Usages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}},
	} {
		have, data, err := r.storedPair(ctx, secret)
		if err != nil {
			return err
		}
		leaf, changed, err := ensureLeaf(have, ca, spec, now)
		if err != nil {
			return fmt.Errorf("etcd certificate %s: %w", secret, err)
		}
		if changed || string(data["ca.crt"]) != string(ca.Cert) {
			if err := r.storePair(ctx, secret, leaf, ca.Cert); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *clusterRun) storedPair(ctx context.Context, name string) (keyPair, map[string][]byte, error) {
	s := &corev1.Secret{}
	err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: name}, s)
	if absent(err) {
		return keyPair{}, nil, nil
	}
	return keyPair{Cert: s.Data[corev1.TLSCertKey], Key: s.Data[corev1.TLSPrivateKeyKey]}, s.Data, err
}

func (r *clusterRun) storePair(ctx context.Context, name string, p keyPair, ca []byte) error {
	return apply(ctx, r.Client, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.cpNS(), Labels: clusterLabels(r.hc.Name, roleEtcd)},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{corev1.TLSCertKey: p.Cert, corev1.TLSPrivateKeyKey: p.Key, "ca.crt": ca},
	})
}

func etcdService(cluster string) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: etcdName(cluster), Namespace: v1.ControlPlaneNamespace(cluster), Labels: clusterLabels(cluster, roleEtcd)},
		Spec: corev1.ServiceSpec{
			ClusterIP: corev1.ClusterIPNone,
			// Members must find each other to become ready.
			PublishNotReadyAddresses: true,
			Selector:                 roleSelector(cluster, roleEtcd).MatchLabels,
			Ports: []corev1.ServicePort{
				{Name: "client", Port: 2379, TargetPort: intstr.FromInt32(2379), Protocol: corev1.ProtocolTCP},
				{Name: "peer", Port: 2380, TargetPort: intstr.FromInt32(2380), Protocol: corev1.ProtocolTCP},
			},
		},
	}
}

func etcdStatefulSet(hc *v1.HostedCluster, tag, storageClass string, have *appsv1.StatefulSet) *appsv1.StatefulSet {
	name, labels := etcdName(hc.Name), clusterLabels(hc.Name, roleEtcd)
	replicas := hc.Spec.Etcd.Replicas
	probe := func(path string, period, failures int32) *corev1.Probe {
		return &corev1.Probe{
			ProbeHandler:  corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr.FromInt32(2381), Scheme: corev1.URISchemeHTTP}},
			PeriodSeconds: period, TimeoutSeconds: 10, FailureThreshold: failures, SuccessThreshold: 1,
		}
	}
	// The claim's size is fixed once made, like its class: a StatefulSet refuses any change there.
	size := hc.Spec.Etcd.Size
	if len(have.Spec.VolumeClaimTemplates) > 0 {
		size = have.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests[corev1.ResourceStorage]
	}
	container := corev1.Container{
		Name:      "etcd",
		Image:     "registry.k8s.io/etcd:" + tag,
		Command:   []string{"etcd"},
		Args:      etcdArgs(hc.Name, replicas, size),
		Env:       []corev1.EnvVar{{Name: "POD_NAME", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.name"}}}},
		Resources: withDefaults(hc.Spec.Etcd.Resources, "100m", "256Mi"),
		Ports: []corev1.ContainerPort{
			{Name: "client", ContainerPort: 2379, Protocol: corev1.ProtocolTCP}, {Name: "peer", ContainerPort: 2380, Protocol: corev1.ProtocolTCP},
			{Name: "metrics", ContainerPort: 2381, Protocol: corev1.ProtocolTCP},
		},
		StartupProbe: probe("/readyz", 5, 60), LivenessProbe: probe("/livez", 10, 8), ReadinessProbe: probe("/readyz", 5, 3),
		SecurityContext: restrictedContainer(),
		VolumeMounts: []corev1.VolumeMount{
			{Name: "data", MountPath: "/var/lib/etcd"}, {Name: "server", MountPath: "/etc/etcd/server", ReadOnly: true},
			{Name: "peer", MountPath: "/etc/etcd/peer", ReadOnly: true},
		},
	}
	claim := corev1.PersistentVolumeClaim{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"},
		ObjectMeta: metav1.ObjectMeta{Name: "data", Labels: labels},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: size}},
		},
	}
	if storageClass != "" {
		claim.Spec.StorageClassName = &storageClass
	}
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: v1.ControlPlaneNamespace(hc.Name), Labels: labels,
			Annotations: map[string]string{annotationMembers: strconv.Itoa(int(replicas))}},
		Spec: appsv1.StatefulSetSpec{
			ServiceName: name, Replicas: &replicas,
			// All at once: a first member alone has no quorum and never becomes ready.
			PodManagementPolicy: appsv1.ParallelPodManagement,
			Selector:            ptrTo(roleSelector(hc.Name, roleEtcd)),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					Containers:                    []corev1.Container{container},
					SecurityContext:               restrictedPod(),
					AutomountServiceAccountToken:  ptrTo(false),
					EnableServiceLinks:            ptrTo(false),
					TerminationGracePeriodSeconds: ptrTo(int64(30)),
					PriorityClassName:             "system-cluster-critical",
					NodeSelector:                  hc.Spec.ControlPlane.NodeSelector,
					Tolerations:                   hc.Spec.ControlPlane.Tolerations,
					TopologySpreadConstraints:     spread(roleSelector(hc.Name, roleEtcd)),
					Volumes:                       []corev1.Volume{secretVolume("server", etcdServerSecret(hc.Name)), secretVolume("peer", etcdPeerSecret(hc.Name))},
				},
			},
			VolumeClaimTemplates: []corev1.PersistentVolumeClaim{claim},
		},
	}
}

func etcdArgs(cluster string, replicas int32, size resource.Quantity) []string {
	self := fmt.Sprintf("$(POD_NAME).%s.%s.svc", etcdName(cluster), v1.ControlPlaneNamespace(cluster))
	return []string{
		"--name=$(POD_NAME)",
		"--data-dir=/var/lib/etcd/data",
		"--listen-client-urls=https://0.0.0.0:2379",
		"--advertise-client-urls=https://" + self + ":2379",
		"--listen-peer-urls=https://0.0.0.0:2380",
		"--initial-advertise-peer-urls=https://" + self + ":2380",
		"--listen-metrics-urls=http://0.0.0.0:2381",
		"--initial-cluster=" + etcdInitialCluster(cluster, replicas),
		"--initial-cluster-token=" + dataStoreName(cluster),
		"--initial-cluster-state=new",
		"--client-cert-auth=true",
		"--trusted-ca-file=/etc/etcd/server/ca.crt",
		"--cert-file=/etc/etcd/server/tls.crt",
		"--key-file=/etc/etcd/server/tls.key",
		"--peer-client-cert-auth=true",
		"--peer-trusted-ca-file=/etc/etcd/peer/ca.crt",
		"--peer-cert-file=/etc/etcd/peer/tls.crt",
		"--peer-key-file=/etc/etcd/peer/tls.key",
		fmt.Sprintf("--quota-backend-bytes=%d", etcdQuota(size)),
		// Five times etcd's own values. On a disk that stops for a second or two (one disk under many machines, a busy
		// node) the members missed heartbeats and voted for a new leader again and again; such a stop now passes.
		// The price: when the leader is really lost, the others notice after 5 to 10 seconds, not after 1 to 2.
		"--heartbeat-interval=500",
		"--election-timeout=5000",
		// The API server waits for these notices to know that what it has read is up to date. kubeadm sets the same.
		"--watch-progress-notify-interval=5s",
		// A member whose data differs from the others' refuses to start, and the members compare a hash whenever old
		// revisions are compacted: an etcd that answers differently from member to member must not go unnoticed.
		"--feature-gates=InitialCorruptCheck=true,CompactHashCheck=true",
	}
}

// etcdQuota is how large the database may grow: less than half the volume, which also holds the log and, while it
// is defragmented, a second copy; never over the 8 GiB etcd recommends.
func etcdQuota(size resource.Quantity) int64 {
	const gib = int64(1) << 30
	return min(max(size.Value()*45/100, gib/4), 8*gib)
}

// dataStore tells Kamaji where this cluster's etcd is. Exclusive: no other control plane may use it, and the API
// server compacts it itself.
func dataStore(cluster string, replicas int32) client.Object {
	ns := v1.ControlPlaneNamespace(cluster)
	ref := func(secret, key string) map[string]any {
		return map[string]any{"secretReference": map[string]any{"name": secret, "namespace": ns, "keyPath": key}}
	}
	u := newObject(gvkDataStore, "", dataStoreName(cluster))
	u.SetLabels(clusterLabels(cluster, roleEtcd))
	u.Object["spec"] = map[string]any{
		"driver": "etcd", "endpoints": anySlice(etcdEndpoints(cluster, replicas)), "exclusive": true,
		"tlsConfig": map[string]any{
			"certificateAuthority": map[string]any{"certificate": ref(etcdCASecret(cluster), "tls.crt"), "privateKey": ref(etcdCASecret(cluster), "tls.key")},
			"clientCertificate":    map[string]any{"certificate": ref(etcdClientSecret(cluster), "tls.crt"), "privateKey": ref(etcdClientSecret(cluster), "tls.key")},
		},
	}
	return u
}
