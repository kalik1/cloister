// Package grants is the RBAC that the gateway depends on and other components apply: what it may read in a
// cluster's control-plane namespace, what its two groups may do inside the hosted cluster, and the rules that let
// a person use the gateway for one cluster. One definition, used by the controller and by the gateway.
package grants

import (
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

// ServiceAccount is the gateway's ServiceAccount, and the name of its Role in a control-plane namespace.
const ServiceAccount = "cloister-gateway"

const viewerExtra = "cloister:viewer-extra"

// ControlPlane is the name of a cluster's Kamaji TenantControlPlane, and of the Service of its API server.
func ControlPlane(cluster string) string { return cluster + "-cp" }

// AdminSecret is the Secret Kamaji keeps the hosted cluster's administrator kubeconfig in.
func AdminSecret(cluster string) string { return ControlPlane(cluster) + "-admin-kubeconfig" }

// CASecret is the Secret Kamaji keeps the hosted cluster's CA in.
func CASecret(cluster string) string { return ControlPlane(cluster) + "-ca" }

// ControlPlaneNamespace lets the gateway, which runs in gatewayNamespace, read the two Secrets it needs of a
// cluster, by name. Without these objects it cannot connect: it has no right on Secrets cluster-wide.
func ControlPlaneNamespace(cluster, gatewayNamespace string) []client.Object {
	meta := metav1.ObjectMeta{
		Name:      ServiceAccount,
		Namespace: cloisterv1.ControlPlaneNamespace(cluster),
		Labels:    map[string]string{cloisterv1.LabelManaged: cloisterv1.ManagedBy, cloisterv1.LabelCluster: cluster},
	}
	return []client.Object{
		&rbacv1.Role{
			TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "Role"},
			ObjectMeta: *meta.DeepCopy(),
			Rules: []rbacv1.PolicyRule{{
				APIGroups: []string{""}, Resources: []string{"secrets"},
				ResourceNames: []string{AdminSecret(cluster), CASecret(cluster)}, Verbs: []string{"get"},
			}},
		},
		&rbacv1.RoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "RoleBinding"},
			ObjectMeta: *meta.DeepCopy(),
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: ServiceAccount},
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: ServiceAccount, Namespace: gatewayNamespace}},
		},
	}
}

// Hosted is the RBAC inside a hosted cluster: the administrators' group is cluster-admin; the viewers' group has
// Kubernetes' own "view", which leaves Secrets out, and the cluster-wide objects below.
func Hosted() []client.Object {
	read := []string{"get", "list", "watch"}
	return []client.Object{
		&rbacv1.ClusterRole{
			TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "ClusterRole"},
			ObjectMeta: hostedMeta(viewerExtra),
			Rules: []rbacv1.PolicyRule{
				// "nodes" alone: nodes/proxy would reach the kubelet, and so every pod.
				{APIGroups: []string{""}, Resources: []string{"nodes", "persistentvolumes", "events"}, Verbs: read},
				{APIGroups: []string{"events.k8s.io"}, Resources: []string{"events"}, Verbs: read},
				{APIGroups: []string{"metrics.k8s.io"}, Resources: []string{"nodes", "pods"}, Verbs: read},
				{APIGroups: []string{"apiextensions.k8s.io"}, Resources: []string{"customresourcedefinitions"}, Verbs: read},
				{APIGroups: []string{"storage.k8s.io"}, Resources: []string{"storageclasses", "csidrivers", "csinodes", "volumeattachments"}, Verbs: read},
				{APIGroups: []string{"networking.k8s.io"}, Resources: []string{"ingressclasses"}, Verbs: read},
				{APIGroups: []string{"scheduling.k8s.io"}, Resources: []string{"priorityclasses"}, Verbs: read},
				{APIGroups: []string{"node.k8s.io"}, Resources: []string{"runtimeclasses"}, Verbs: read},
			},
		},
		hostedBinding("cloister:admins", "cluster-admin", api.RoleAdmin),
		hostedBinding("cloister:viewers", "view", api.RoleViewer),
		hostedBinding("cloister:viewers-extra", viewerExtra, api.RoleViewer),
	}
}

func hostedMeta(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Labels: map[string]string{cloisterv1.LabelManaged: cloisterv1.ManagedBy}}
}

func hostedBinding(name, clusterRole string, role api.Role) *rbacv1.ClusterRoleBinding {
	return &rbacv1.ClusterRoleBinding{
		TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "ClusterRoleBinding"},
		ObjectMeta: hostedMeta(name),
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: clusterRole},
		Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: role.Group()}},
	}
}

// ClusterRules are the rules on the gateway that a person needs for one cluster, with a role there. The
// management API server checks the HTTP method's own verb on the subresource in the path before it calls the
// gateway: hence every verb on proxy, and "kubeconfig" beside the right to a kind of kubeconfig.
func ClusterRules(cluster string, role api.Role) []rbacv1.PolicyRule {
	rule := func(verbs []string, subresources ...string) rbacv1.PolicyRule {
		resources := make([]string, 0, len(subresources))
		for _, s := range subresources {
			resources = append(resources, api.ResourceClusters+"/"+s)
		}
		return rbacv1.PolicyRule{APIGroups: []string{api.GroupName}, Resources: resources, ResourceNames: []string{cluster}, Verbs: verbs}
	}
	if role == api.RoleAdmin {
		return []rbacv1.PolicyRule{
			rule([]string{"get", "create", "update", "patch", "delete"}, api.SubresourceProxy),
			rule([]string{"create"}, api.SubresourceKubeconfig, api.SubresourceViewerKubeconfig, api.SubresourceAdminKubeconfig, api.SubresourceJoinToken),
		}
	}
	// "create" lets a reader ask who they are and what they may do in the hosted cluster, and no more: the gateway
	// forwards no other POST without "update" (hosted.Decide).
	return []rbacv1.PolicyRule{
		rule([]string{"get", "create"}, api.SubresourceProxy),
		rule([]string{"create"}, api.SubresourceKubeconfig, api.SubresourceViewerKubeconfig),
	}
}
