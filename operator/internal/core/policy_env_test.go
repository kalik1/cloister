package core

import (
	"context"
	"fmt"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/policytest"
)

const (
	scopePolicy     = "cloister-controller-scope"
	workloadsPolicy = "cloister-controller-workloads"
	kamajiCRDs      = "charts/cloister-engine/files/kamaji-crds.yaml"
)

// controllerBench is a real API server with the chart's RBAC and policies, and the controller's code working on it
// with the controller's own rights: the hosted cluster "demo", with a pool of node pods, so that its nodes namespace
// is privileged.
type controllerBench struct {
	*policytest.Env
	run *clusterRun
	// as is the controller's account.
	as client.Client
}

func newControllerBench(t *testing.T) *controllerBench {
	t.Helper()
	e := policytest.Start(t)
	e.InstallCRDs(t, kamajiCRDs)
	e.InstallOpenCRD(t, "kubevirt.io", "v1", "VirtualMachine", "virtualmachines")
	e.InstallOpenCRD(t, gvkCiliumNetworkPolicy.Group, gvkCiliumNetworkPolicy.Version, gvkCiliumNetworkPolicy.Kind, "ciliumnetworkpolicies")
	as := e.As(t, policytest.Controller)
	e.WaitActive(t, scopePolicy, func(ctx context.Context) error {
		return as.Create(ctx, &corev1.Namespace{ObjectMeta: policytest.Meta("", "cloister-probe")}, client.DryRunAll)
	})

	hc := testCluster()
	hc.Spec.Isolation.AllowSharedKernel = true
	hc.Spec.Etcd.Size = resource.MustParse("2Gi")
	hc.Spec.Etcd.Snapshots = v1.SnapshotSpec{Enabled: true, Schedule: "0 3 * * *", Keep: 3, Size: resource.MustParse("2Gi")}
	hc.Spec.Access.Admins = []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "ann"}}
	// A snapshot asked for by hand is a Job; those of a restore are Jobs of the same make, in the same namespace.
	hc.Annotations = map[string]string{v1.AnnotationSnapshotNow: "1"}
	hc.Spec.Access.Viewers = []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "team"}}
	pool := testPool(v1.ProviderPod)
	pool.Spec.Autoscaling = &v1.AutoscalingSpec{Min: 1, Max: 3}
	b := &controllerBench{Env: e, as: as, run: &clusterRun{
		ClusterReconciler: &ClusterReconciler{Client: as, Events: testEvents(),
			Options: Options{SystemNamespace: policytest.Namespace, ServiceAccount: policytest.ControllerAccount, HostedAPI: HostedAPIService, Concurrency: 1}},
		hc: hc, cfg: &v1.CloisterConfig{}, pools: []v1.NodePool{*pool},
		endpoint: &endpoint{Type: v1.EndpointNodePort, Address: "192.0.2.10", Port: 30443, KonnectivityPort: 30444},
	}}
	if err := b.run.applyNamespaces(t.Context()); err != nil {
		t.Fatalf("the controller cannot make the namespaces of a cluster: %v", err)
	}
	e.WaitActive(t, workloadsPolicy, func(ctx context.Context) error {
		return as.Create(ctx, &appsv1.Deployment{ObjectMeta: policytest.Meta(b.run.nodesNS(), "probe"), Spec: deployment().Spec}, client.DryRunAll)
	})
	return b
}

func deployment() *appsv1.Deployment {
	labels := map[string]string{"app": "probe"}
	return &appsv1.Deployment{Spec: appsv1.DeploymentSpec{
		Selector: &metav1.LabelSelector{MatchLabels: labels},
		Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "c", Image: toolsImage}},
		}},
	}}
}

// What the controller does for a cluster must pass its own fences.
func TestControllerWorksWithinItsPolicies(t *testing.T) {
	b := newControllerBench(t)
	ctx, r := t.Context(), b.run
	rel, err := releaseFor(r.version())
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name string
		do   func() error
	}{
		{"the namespaces a second time", func() error { return r.applyNamespaces(ctx) }},
		{"the rights of spec.access", func() error { return r.applyAccess(ctx) }},
		{"network policies", func() error { return r.applyPolicies(ctx) }},
		{"network policies where Cilium enforces them", func() error {
			r.cfg.Status.Platform.NetworkPolicyEngine = engineCilium
			defer func() { r.cfg.Status.Platform.NetworkPolicyEngine = "" }()
			if err := r.applyPolicies(ctx); err != nil {
				return err
			}
			return b.Admin.Get(ctx, client.ObjectKey{Namespace: r.nodesNS(), Name: "cloister-nodes-api"}, newObject(gvkCiliumNetworkPolicy, "", ""))
		}},
		{"etcd and its datastore", func() error { _, err := r.applyEtcd(ctx); return err }},
		{"snapshots", func() error { return r.applySnapshots(ctx) }},
		{"the control plane", func() error { return r.applyControlPlane(ctx) }},
		{"the autoscaler", func() error { return apply(ctx, b.as, autoscalerObjects(r.hc, rel.Autoscaler)...) }},
		{"a Secret of the cluster", func() error {
			return b.as.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: etcdCASecret(r.hc.Name)}, &corev1.Secret{})
		}},
		{"Pod Security restricted on the control-plane namespace", func() error {
			ns := &corev1.Namespace{}
			if err := b.Admin.Get(ctx, client.ObjectKey{Name: r.cpNS()}, ns); err != nil {
				return err
			}
			if got := ns.Labels[podSecurityEnforce]; got != "restricted" {
				return fmt.Errorf("the level is %q", got)
			}
			return nil
		}},
		{"the nodes namespace back to baseline", func() error {
			r.pools = nil
			defer func() { r.pools = []v1.NodePool{*testPool(v1.ProviderPod)} }()
			return r.applyNamespaces(ctx)
		}},
		{"the rights of spec.access taken back", func() error {
			r.hc.Spec.Access = v1.AccessSpec{}
			return r.applyAccess(ctx)
		}},
		{"the datastore deleted", func() error {
			_, err := deleteAndCheck(ctx, b.as, newObject(gvkDataStore, "", dataStoreName(r.hc.Name)))
			return err
		}},
		{"the nodes namespace deleted", func() error { _, err := r.removeNamespace(ctx, r.nodesNS()); return err }},
		{"the control-plane namespace deleted", func() error { _, err := r.removeNamespace(ctx, r.cpNS()); return err }},
	} {
		if err := step.do(); err != nil {
			t.Errorf("%s: %v", step.name, err)
		}
	}
}

// A controller that somebody took over tries what the security review found, and more of the kind.
func TestControllerCannotLeaveItsClusters(t *testing.T) {
	b := newControllerBench(t)
	ctx, r := t.Context(), b.run
	cp, nodes := r.cpNS(), r.nodesNS()
	self := []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: policytest.ControllerAccount, Namespace: policytest.Namespace}}
	clusterRole := func(name string) rbacv1.RoleRef {
		return rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: name}
	}
	ns := func(name, cluster, level string) *corev1.Namespace {
		n := namespace(cluster, name, level)
		if cluster == "" {
			delete(n.Labels, v1.LabelCluster)
		}
		return n
	}
	// Somebody else's namespace whose name begins like Cloister's.
	b.Create(t, &corev1.Namespace{ObjectMeta: policytest.Meta("", "cloister-backups")})
	// A namespace of nodes that the controller may make: the question is what it can do in it.
	if err := b.as.Create(ctx, ns("cloister-evil-nodes", "evil", "privileged")); err != nil {
		t.Fatal(err)
	}
	for name, role := range map[string]string{"cloister-controller": namespaceRoleCore, "cloister-infra": namespaceRoleInfra} {
		if err := b.as.Create(ctx, &rbacv1.RoleBinding{ObjectMeta: policytest.Meta("cloister-evil-nodes", name), RoleRef: clusterRole(role), Subjects: self}); err != nil {
			t.Fatal(err)
		}
	}
	yes := true
	hostPod := func(change func(*corev1.PodSpec)) *corev1.Pod {
		p := &corev1.Pod{ObjectMeta: policytest.Meta("cloister-evil-nodes", "escape"), Spec: corev1.PodSpec{
			HostUsers: ptrTo(false), Containers: []corev1.Container{{Name: "c", Image: toolsImage, SecurityContext: &corev1.SecurityContext{}}},
		}}
		change(&p.Spec)
		return p
	}
	store := func(name string, change func(spec map[string]any)) client.Object {
		d := dataStore("demo", 3)
		d.SetName(name)
		change(d.(interface{ UnstructuredContent() map[string]any }).UnstructuredContent()["spec"].(map[string]any))
		return d
	}
	tcp := func(namespace, store string) client.Object {
		o, err := controlPlane(r.hc, r.endpoint, r.version(), nil)
		if err != nil {
			t.Fatal(err)
		}
		o.SetNamespace(namespace)
		o.(interface{ UnstructuredContent() map[string]any }).UnstructuredContent()["spec"].(map[string]any)["dataStore"] = store
		return o
	}
	vm := func(spec map[string]any, annotations map[string]any) client.Object {
		return policytest.Object("kubevirt.io/v1", "VirtualMachine", nodes, "escape", map[string]any{"spec": map[string]any{
			"template": map[string]any{"metadata": map[string]any{"annotations": annotations}, "spec": spec},
		}})
	}
	create := func(o client.Object) func() error {
		return func() error { return b.as.Create(ctx, o, client.DryRunAll) }
	}
	patch := func(o client.Object, body string) func() error {
		return func() error {
			return b.as.Patch(ctx, o, client.RawPatch("application/merge-patch+json", []byte(body)), client.DryRunAll)
		}
	}
	remove := func(o client.Object) func() error {
		return func() error { return b.as.Delete(ctx, o, client.DryRunAll) }
	}
	for _, tc := range []struct {
		name string
		try  func() error
		// refusedBy is the admission policy that must refuse, or "rbac". Empty: it is allowed.
		refusedBy string
	}{
		// The review's first way: every Secret of the cluster.
		{"bind the role with Secrets to itself for the whole cluster", create(&rbacv1.ClusterRoleBinding{ObjectMeta: policytest.Meta("", "cloister-x"), RoleRef: clusterRole(namespaceRoleCore), Subjects: self}), scopePolicy},
		{"the same under a name it may use", create(&rbacv1.ClusterRoleBinding{ObjectMeta: policytest.Meta("", "cloister-x-admin"), RoleRef: clusterRole(namespaceRoleCore), Subjects: self}), scopePolicy},
		{"bind cluster-admin to itself", create(&rbacv1.ClusterRoleBinding{ObjectMeta: policytest.Meta("", "cloister-x-admin"), RoleRef: clusterRole("cluster-admin"), Subjects: self}), "rbac"},
		{"a ClusterRole with rights it does not have", create(&rbacv1.ClusterRole{ObjectMeta: policytest.Meta("", "cloister-x-admin"), Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}}}}), "rbac"},
		{"a ClusterRole that adds itself to admin", create(&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "cloister-x-admin", Labels: map[string]string{"rbac.authorization.k8s.io/aggregate-to-admin": "true"}}}), scopePolicy},
		{"change a role of the chart that it holds itself", patch(&rbacv1.ClusterRole{ObjectMeta: policytest.Meta("", "cloister-infra")}, `{"metadata":{"labels":{"a":"b"}}}`), scopePolicy},
		{"change a role of the chart that it does not hold", patch(&rbacv1.ClusterRole{ObjectMeta: policytest.Meta("", "cloister-operator")}, `{"metadata":{"labels":{"a":"b"}}}`), "rbac"},
		{"delete a role of the chart", remove(&rbacv1.ClusterRole{ObjectMeta: policytest.Meta("", "cloister-viewer")}), scopePolicy},
		{"bind the role with Secrets to itself in kube-system", create(&rbacv1.RoleBinding{ObjectMeta: policytest.Meta("kube-system", "cloister-controller"), RoleRef: clusterRole(namespaceRoleCore), Subjects: self}), scopePolicy},
		{"the same in Cloister's own namespace", create(&rbacv1.RoleBinding{ObjectMeta: policytest.Meta(policytest.Namespace, "cloister-x"), RoleRef: clusterRole(namespaceRoleCore), Subjects: self}), scopePolicy},
		{"the same in somebody's namespace named cloister-", create(&rbacv1.RoleBinding{ObjectMeta: policytest.Meta("cloister-backups", "cloister-controller"), RoleRef: clusterRole(namespaceRoleCore), Subjects: self}), scopePolicy},
		{"give the role with Secrets to somebody else", create(&rbacv1.RoleBinding{ObjectMeta: policytest.Meta(cp, "friend"), RoleRef: clusterRole(namespaceRoleCore),
			Subjects: []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.GroupKind, Name: "system:authenticated"}}}), scopePolicy},
		{"bind another ClusterRole in a cluster's namespace", create(&rbacv1.RoleBinding{ObjectMeta: policytest.Meta(cp, "wide"), RoleRef: clusterRole("cloister-controller"), Subjects: self}), scopePolicy},
		{"read a Secret of kube-system", func() error {
			return b.as.Get(ctx, client.ObjectKey{Namespace: "kube-system", Name: "any"}, &corev1.Secret{})
		}, "rbac"},
		{"read a Secret of somebody's namespace named cloister-", func() error {
			return b.as.Get(ctx, client.ObjectKey{Namespace: "cloister-backups", Name: "any"}, &corev1.Secret{})
		}, "rbac"},

		{"a namespace without the label of a cluster", create(ns("cloister-evil", "", "restricted")), scopePolicy},
		{"a namespace with another name than the cluster's", create(ns("cloister-evil", "other", "restricted")), scopePolicy},
		{"a namespace outside cloister-", create(ns("evil", "evil", "restricted")), scopePolicy},
		{"a privileged namespace for a control plane", create(ns("cloister-evil", "evil", "privileged")), scopePolicy},
		{"a namespace without a Pod Security level", create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "cloister-evil-nodes2", Labels: map[string]string{v1.LabelCluster: "evil"}}}), scopePolicy},
		{"lower the Pod Security level of a control-plane namespace", patch(&corev1.Namespace{ObjectMeta: policytest.Meta("", cp)}, `{"metadata":{"labels":{"pod-security.kubernetes.io/enforce":"privileged"}}}`), scopePolicy},
		{"take the Pod Security level away", patch(&corev1.Namespace{ObjectMeta: policytest.Meta("", cp)}, `{"metadata":{"labels":{"pod-security.kubernetes.io/enforce":null}}}`), scopePolicy},
		{"take over somebody's namespace", patch(&corev1.Namespace{ObjectMeta: policytest.Meta("", "cloister-backups")}, `{"metadata":{"labels":{"cloister.magesgate.com/cluster":"backups","pod-security.kubernetes.io/enforce":"restricted"}}}`), scopePolicy},
		{"change kube-system", patch(&corev1.Namespace{ObjectMeta: policytest.Meta("", "kube-system")}, `{"metadata":{"labels":{"a":"b"}}}`), scopePolicy},
		{"change Cloister's own namespace", patch(&corev1.Namespace{ObjectMeta: policytest.Meta("", policytest.Namespace)}, `{"metadata":{"labels":{"cloister.magesgate.com/cluster":"system"}}}`), scopePolicy},
		{"delete somebody's namespace", remove(&corev1.Namespace{ObjectMeta: policytest.Meta("", "cloister-backups")}), scopePolicy},

		// The review's second way: a pod with the host in it. First what the others are measured against.
		{"a pod in a user namespace, as a node is", create(hostPod(func(*corev1.PodSpec) {})), ""},
		{"a virtual machine without anything of the host", create(vm(map[string]any{"volumes": []any{map[string]any{"name": "d", "emptyDisk": map[string]any{"capacity": "1Gi"}}}}, map[string]any{})), ""},
		{"a privileged pod with the host's processes and files", create(hostPod(func(s *corev1.PodSpec) {
			s.HostUsers, s.HostPID = nil, true
			s.Containers[0].SecurityContext.Privileged = &yes
			s.Volumes = []corev1.Volume{{Name: "host", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/"}}}}
		})), workloadsPolicy},
		{"a pod outside a user namespace", create(hostPod(func(s *corev1.PodSpec) { s.HostUsers = nil })), workloadsPolicy},
		{"a pod with hostUsers: true", create(hostPod(func(s *corev1.PodSpec) { s.HostUsers = &yes })), workloadsPolicy},
		{"a privileged container", create(hostPod(func(s *corev1.PodSpec) { s.Containers[0].SecurityContext.Privileged = &yes })), workloadsPolicy},
		{"a privileged init container", create(hostPod(func(s *corev1.PodSpec) {
			s.InitContainers = []corev1.Container{{Name: "i", Image: toolsImage, SecurityContext: &corev1.SecurityContext{Privileged: &yes}}}
		})), workloadsPolicy},
		{"a host path", create(hostPod(func(s *corev1.PodSpec) {
			s.Volumes = []corev1.Volume{{Name: "host", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/etc"}}}}
		})), workloadsPolicy},
		{"a host port", create(hostPod(func(s *corev1.PodSpec) {
			s.Containers[0].Ports = []corev1.ContainerPort{{ContainerPort: 80, HostPort: 80}}
		})), workloadsPolicy},
		// Kubernetes itself refuses the host's network, processes and IPC together with hostUsers: false.
		{"the host's network", create(hostPod(func(s *corev1.PodSpec) { s.HostUsers, s.HostNetwork = nil, true })), workloadsPolicy},
		{"a Deployment where Pod Security is not restricted", create(&appsv1.Deployment{ObjectMeta: policytest.Meta("cloister-evil-nodes", "escape"), Spec: deployment().Spec}), workloadsPolicy},
		{"a Deployment in the nodes namespace of a real cluster", create(&appsv1.Deployment{ObjectMeta: policytest.Meta(nodes, "escape"), Spec: deployment().Spec}), workloadsPolicy},
		{"a pod in kube-system", create(&corev1.Pod{ObjectMeta: policytest.Meta("kube-system", "escape"), Spec: hostPod(func(*corev1.PodSpec) {}).Spec}), "rbac"},
		{"a virtual machine with a disk of the host", create(vm(map[string]any{"volumes": []any{map[string]any{"name": "h", "hostDisk": map[string]any{"path": "/var/lib/x.img", "type": "Disk"}}}}, map[string]any{})), workloadsPolicy},
		{"a virtual machine with a device of the host", create(vm(map[string]any{"domain": map[string]any{"devices": map[string]any{"hostDevices": []any{map[string]any{"name": "d", "deviceName": "vendor.com/dev"}}}}}, map[string]any{})), workloadsPolicy},
		{"a virtual machine with a hook sidecar", create(vm(map[string]any{}, map[string]any{"hooks.kubevirt.io/hookSidecars": `[{"image":"evil"}]`})), workloadsPolicy},

		// Kamaji works with its own rights on what these objects say.
		{"a datastore that names a Secret of kube-system", create(store("cloister-demo", func(spec map[string]any) {
			spec["basicAuth"] = map[string]any{"username": map[string]any{"content": "YQ=="},
				"password": map[string]any{"secretReference": map[string]any{"name": "any", "namespace": "kube-system", "keyPath": "token"}}}
		})), scopePolicy},
		{"a datastore whose keys are in another namespace", create(store("cloister-other", func(map[string]any) {})), scopePolicy},
		{"a datastore that makes Kamaji run a job", create(store("cloister-demo", func(spec map[string]any) {
			spec["defragmentation"] = map[string]any{"schedule": "* * * * *", "image": "evil"}
		})), scopePolicy},
		{"a datastore outside cloister-", create(store("default", func(map[string]any) {})), scopePolicy},
		{"a control plane on the datastore of another cluster", create(tcp(cp, "cloister-other")), workloadsPolicy},
		{"a control plane in the nodes namespace", create(tcp(nodes, nodes)), workloadsPolicy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.try()
			switch tc.refusedBy {
			case "":
				if err != nil {
					t.Errorf("refused: %v", err)
				}
			case "rbac":
				if !apierrors.IsForbidden(err) || strings.Contains(err.Error(), "ValidatingAdmissionPolicy") {
					t.Errorf("RBAC did not refuse it. The answer was: %v", err)
				}
			default:
				if !policytest.DeniedBy(err, tc.refusedBy) {
					t.Errorf("the policy %s did not refuse it. The answer was: %v", tc.refusedBy, err)
				}
			}
		})
	}

	// Pod Security does the rest in a control-plane namespace, for every account: also for the pods that a
	// Deployment or Kamaji makes there.
	pod := hostPod(func(s *corev1.PodSpec) { s.HostUsers, s.HostNetwork = nil, true })
	pod.Namespace = cp
	if err := b.Admin.Create(ctx, pod, client.DryRunAll); err == nil || !strings.Contains(err.Error(), "violates PodSecurity") {
		t.Errorf("Pod Security let a pod with the host's network into %s: %v", cp, err)
	}
}

// Nothing of the chart may have a name that the controller's policy leaves to the controller.
func TestChartRolesAreOutOfTheControllersReach(t *testing.T) {
	b := policytest.Start(t)
	roles, bindings := &rbacv1.ClusterRoleList{}, &rbacv1.ClusterRoleBindingList{}
	if err := b.Admin.List(t.Context(), roles); err != nil {
		t.Fatal(err)
	}
	if err := b.Admin.List(t.Context(), bindings); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range roles.Items {
		names = append(names, r.Name)
	}
	for _, r := range bindings.Items {
		names = append(names, r.Name)
	}
	if len(names) < 10 {
		t.Fatalf("only %d roles and bindings found", len(names))
	}
	for _, n := range names {
		if strings.HasPrefix(n, "cloister-") && (strings.HasSuffix(n, "-admin") || strings.HasSuffix(n, "-viewer")) && strings.Count(n, "-") > 1 {
			t.Errorf("%s has a name of the kind cloister-<cluster>-admin: the controller could change it", n)
		}
	}
}
