package core

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/grants"
)

// ClusterRoles of the chart that the controller binds itself to, in the two namespaces of a cluster only. This is
// how it works on Secrets without a right on the Secrets of the whole management cluster.
const (
	namespaceRoleCore  = "cloister-controller-namespace"
	namespaceRoleInfra = "cloister-infra-namespace"
)

const (
	podSecurityEnforce = "pod-security.kubernetes.io/enforce"
	podSecurityWarn    = "pod-security.kubernetes.io/warn"
)

// applyNamespaces makes the two namespaces, what the controllers and the gateway may do there, and their limits.
func (r *clusterRun) applyNamespaces(ctx context.Context) error {
	cp, nodes := r.cpNS(), r.nodesNS()
	for _, ns := range []string{cp, nodes} {
		if err := r.claimNamespace(ctx, ns); err != nil {
			return err
		}
	}
	level := "baseline"
	if r.hasSharedKernelPool() {
		// Node pods run a kubelet: they need more than baseline allows. What keeps them in is the user namespace.
		level = "privileged"
	}
	objs := []client.Object{namespace(r.hc.Name, cp, "restricted"), namespace(r.hc.Name, nodes, level)}
	for _, ns := range []string{cp, nodes} {
		for binding, role := range map[string]string{"cloister-controller": namespaceRoleCore, "cloister-infra": namespaceRoleInfra} {
			objs = append(objs, &rbacv1.RoleBinding{
				ObjectMeta: metav1.ObjectMeta{Name: binding, Namespace: ns, Labels: clusterLabels(r.hc.Name, "")},
				RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
				Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: r.Options.ServiceAccount, Namespace: r.Options.SystemNamespace}},
			})
		}
	}
	objs = append(objs, grants.ControlPlaneNamespace(r.hc.Name, r.Options.SystemNamespace)...)
	objs = append(objs, limitRange(r.hc.Name, cp), limitRange(r.hc.Name, nodes))
	if err := apply(ctx, r.Client, objs...); err != nil {
		return err
	}
	return r.applyQuotas(ctx)
}

// claimNamespace refuses a namespace that somebody else made: Cloister would take over, and at the end delete,
// what is in it.
func (r *clusterRun) claimNamespace(ctx context.Context, name string) error {
	ns := &corev1.Namespace{}
	err := r.Get(ctx, client.ObjectKey{Name: name}, ns)
	if absent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if ns.Labels[v1.LabelCluster] != r.hc.Name {
		return fmt.Errorf("the namespace %s exists and is not of this cluster: remove it, or give the cluster another name", name)
	}
	if ns.DeletionTimestamp != nil {
		return fmt.Errorf("the namespace %s of an earlier cluster is still being deleted", name)
	}
	return nil
}

func namespace(cluster, name, level string) *corev1.Namespace {
	labels := clusterLabels(cluster, "")
	labels[podSecurityEnforce], labels[podSecurityWarn] = level, level
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
}

// limitRange gives containers that ask for nothing a small request: under a quota they would not start otherwise.
func limitRange(cluster, ns string) *corev1.LimitRange {
	return &corev1.LimitRange{
		ObjectMeta: metav1.ObjectMeta{Name: "cloister", Namespace: ns, Labels: clusterLabels(cluster, "")},
		Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
			Type: corev1.LimitTypeContainer,
			DefaultRequest: corev1.ResourceList{
				corev1.ResourceCPU: resource.MustParse("25m"), corev1.ResourceMemory: resource.MustParse("64Mi"),
			},
		}}},
	}
}

// machinesResource counts nodes in a ResourceQuota.
const machinesResource = corev1.ResourceName("count/cloistermachines.infrastructure.cloister.magesgate.com")

// applyQuotas caps the nodes namespace by what nodes use, and the control-plane namespace by how many there are.
func (r *clusterRun) applyQuotas(ctx context.Context) error {
	nodes, machines := quotas(r.hc, r.pools)
	for ns, hard := range map[string]corev1.ResourceList{r.nodesNS(): nodes, r.cpNS(): machines} {
		rq := &corev1.ResourceQuota{
			ObjectMeta: metav1.ObjectMeta{Name: "cloister", Namespace: ns, Labels: clusterLabels(r.hc.Name, "")},
			Spec:       corev1.ResourceQuotaSpec{Hard: hard},
		}
		if len(hard) == 0 {
			if _, err := deleteAndCheck(ctx, r.Client, rq); err != nil {
				return err
			}
			continue
		}
		if err := apply(ctx, r.Client, rq); err != nil {
			return err
		}
	}
	return nil
}

// quotas are the limits of the nodes namespace and of the control-plane namespace.
func quotas(hc *v1.HostedCluster, pools []v1.NodePool) (nodes, machines corev1.ResourceList) {
	q := hc.Spec.Isolation.Quota
	// Always there, also with the add-on off: the addresses come from a pool that every cluster shares, and nothing
	// else in this namespace may take one.
	nodes = corev1.ResourceList{corev1.ResourceServicesLoadBalancers: *resource.NewQuantity(int64(maxLoadBalancers(hc)), resource.DecimalSI)}
	if q.CPU != nil {
		nodes[corev1.ResourceRequestsCPU] = *q.CPU
	}
	if q.Memory != nil {
		nodes[corev1.ResourceRequestsMemory] = *q.Memory
	}
	if q.Storage != nil {
		nodes[corev1.ResourceRequestsStorage] = *q.Storage
	}
	machines = corev1.ResourceList{}
	if q.Nodes != nil {
		// A rolling replacement makes the new node first: without room for it the rollout would never move.
		machines[machinesResource] = *resource.NewQuantity(int64(*q.Nodes)+int64(rolloutRoom(pools, *q.Nodes)), resource.DecimalSI)
	}
	return nodes, machines
}

// rolloutRoom is how many nodes more than the quota may exist while pools replace their nodes.
//
// A pool decides its own maxSurge, so the number itself must not count: it would raise the limit it stands under.
// One node for each pool that replaces by making the new node first is enough for every rollout to move, and never
// more than the quota once again, however many pools there are. Physical machines have no other limit than this one.
func rolloutRoom(pools []v1.NodePool, quota int32) int32 {
	var room int32
	for i := range pools {
		if wantedReplicas(&pools[i]) > 0 && rolloutSurge(&pools[i]) > 0 {
			room++
		}
	}
	return min(room, max(quota, 0))
}
