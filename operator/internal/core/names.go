package core

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Kinds of other projects. They are handled as unstructured: no Go dependency on them.
var (
	gvkTenantControlPlane = schema.GroupVersionKind{Group: "kamaji.clastix.io", Version: "v1alpha1", Kind: "TenantControlPlane"}
	gvkDataStore          = schema.GroupVersionKind{Group: "kamaji.clastix.io", Version: "v1alpha1", Kind: "DataStore"}
	gvkCluster            = schema.GroupVersionKind{Group: "cluster.x-k8s.io", Version: "v1beta2", Kind: "Cluster"}
	gvkMachineDeployment  = schema.GroupVersionKind{Group: "cluster.x-k8s.io", Version: "v1beta2", Kind: "MachineDeployment"}
	gvkMachine            = schema.GroupVersionKind{Group: "cluster.x-k8s.io", Version: "v1beta2", Kind: "Machine"}
	gvkMachineSet         = schema.GroupVersionKind{Group: "cluster.x-k8s.io", Version: "v1beta2", Kind: "MachineSet"}
	gvkMachineHealthCheck = schema.GroupVersionKind{Group: "cluster.x-k8s.io", Version: "v1beta2", Kind: "MachineHealthCheck"}
	gvkKubeadmTemplate    = schema.GroupVersionKind{Group: "bootstrap.cluster.x-k8s.io", Version: "v1beta2", Kind: "KubeadmConfigTemplate"}
	gvkIngressRouteTCP    = schema.GroupVersionKind{Group: "traefik.io", Version: "v1alpha1", Kind: "IngressRouteTCP"}
	gvkK4allConfig        = schema.GroupVersionKind{Group: "k4all.magesgate.com", Version: "v1alpha1", Kind: "ClusterConfig"}
	gvkIPAddressPool      = schema.GroupVersionKind{Group: "metallb.io", Version: "v1beta1", Kind: "IPAddressPool"}
	gvkCalicoPool         = schema.GroupVersionKind{Group: "crd.projectcalico.org", Version: "v1", Kind: "IPPool"}
)

// secretTypeClusterAPI is the type Cluster API wants on its Secrets.
const secretTypeClusterAPI = corev1.SecretType("cluster.x-k8s.io/secret")

// labelCAPICluster is the label Cluster API finds a cluster's objects by.
const labelCAPICluster = "cluster.x-k8s.io/cluster-name"

// Values of the role label.
const (
	roleControlPlane = "control-plane"
	roleEtcd         = "etcd"
	roleSnapshot     = "etcd-snapshot"
	// roleRestoreSource serves a snapshot to the members, roleRestore writes it to one of them, roleRestoreVerify asks
	// the members afterwards whether they hold the same.
	roleRestoreSource = "etcd-restore-source"
	roleRestore       = "etcd-restore"
	roleRestoreVerify = "etcd-restore-verify"
	roleAutoscaler    = "autoscaler"
	roleNode          = "node"
)

func tcpName(cluster string) string       { return cluster + "-cp" }
func dataStoreName(cluster string) string { return "cloister-" + cluster }
func etcdName(cluster string) string      { return cluster + "-etcd" }

// snapshotName is short: the name of a CronJob has at most 52 characters, and a cluster's may have 40.
func snapshotName(cluster string) string { return cluster + "-snapshots" }

func autoscalerName(cluster string) string { return cluster + "-autoscaler" }

// clusterLabels are on every object of a hosted cluster.
func clusterLabels(cluster, role string) map[string]string {
	l := map[string]string{v1.LabelManaged: v1.ManagedBy, v1.LabelCluster: cluster}
	if role != "" {
		l[v1.LabelRole] = role
	}
	return l
}

// newObject starts an unstructured object.
func newObject(gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

// newList starts an unstructured list of a kind.
func newList(gvk schema.GroupVersionKind) *unstructured.UnstructuredList {
	l := &unstructured.UnstructuredList{}
	l.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
	return l
}
