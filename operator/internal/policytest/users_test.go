package policytest_test

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
	"github.com/kalik1/cloister/operator/internal/gateway/grants"
	"github.com/kalik1/cloister/operator/internal/policytest"
)

const (
	specPolicy     = "cloister-hostedcluster-spec"
	lifetimePolicy = "cloister-object-lifetime"
	garbage        = "system:serviceaccount:kube-system:generic-garbage-collector"
)

// stranger is an owner that does not exist: the garbage collector deletes what it is said to own.
var stranger = metav1.OwnerReference{APIVersion: "v1", Kind: "ConfigMap", Name: "nobody", UID: "0b5a1c7e-0000-4000-8000-000000000000"}

// people makes a cluster with a pool, and the people the chart's roles are for:
//
//	olga    cloister-operator
//	ada     cloister-admin
//	ann     cloister-operator, and administrator of the cluster demo as spec.access makes one
//	piet    may patch NodePools and nothing else, by a role of the installation's own
func people(t *testing.T) *policytest.Env {
	t.Helper()
	e := policytest.Start(t)
	ns := v1.ControlPlaneNamespace("demo")
	access := rbacv1.PolicyRule{APIGroups: []string{v1.GroupVersion.Group}, Resources: []string{"nodepools", "nodepools/scale"}, Verbs: []string{"create", "update", "patch", "delete"}}
	e.Create(t,
		&corev1.Namespace{ObjectMeta: policytest.Meta("", ns)},
		&v1.HostedCluster{
			ObjectMeta: metav1.ObjectMeta{Name: "demo", Finalizers: []string{v1.Finalizer}},
			Spec:       v1.HostedClusterSpec{KubernetesVersion: "v1.36.8", Endpoint: v1.EndpointSpec{Type: v1.EndpointPassthrough}},
		},
		&v1.NodePool{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "workers", Finalizers: []string{v1.Finalizer}},
			Spec:       v1.NodePoolSpec{ClusterName: "demo", Provider: v1.ProviderVM},
		},
		&rbacv1.ClusterRole{ObjectMeta: policytest.Meta("", "demo-admin"), Rules: grants.ClusterRules("demo", api.RoleAdmin)},
		&rbacv1.ClusterRole{ObjectMeta: policytest.Meta("", "pool-patcher"), Rules: []rbacv1.PolicyRule{
			{APIGroups: []string{v1.GroupVersion.Group}, Resources: []string{"nodepools"}, Verbs: []string{"get", "patch"}},
		}},
		// What the controller gives the administrators of spec.access in the cluster's namespace.
		&rbacv1.Role{ObjectMeta: policytest.Meta(ns, "cloister-access-admin"), Rules: []rbacv1.PolicyRule{access}},
		&rbacv1.RoleBinding{ObjectMeta: policytest.Meta(ns, "cloister-access-admin"),
			RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: "cloister-access-admin"},
			Subjects: []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "ann"}}},
	)
	for user, roles := range map[string][]string{
		"olga": {"cloister-operator"}, "ada": {"cloister-admin"}, "ann": {"cloister-operator", "demo-admin"}, "piet": {"pool-patcher"},
	} {
		for _, role := range roles {
			e.Grant(t, user, role)
		}
	}
	olga := e.As(t, "olga")
	e.WaitActive(t, specPolicy, func(ctx context.Context) error {
		return change(ctx, olga, &v1.HostedCluster{ObjectMeta: policytest.Meta("", "demo")}, func(o client.Object) { o.(*v1.HostedCluster).Spec.Paused = true })
	})
	e.WaitActive(t, lifetimePolicy, func(ctx context.Context) error {
		return change(ctx, olga, &v1.HostedCluster{ObjectMeta: policytest.Meta("", "demo")}, func(o client.Object) { o.SetFinalizers(nil) })
	})
	return e
}

// change reads an object and sends a changed one as a dry run: the API server decides, and stores nothing.
func change(ctx context.Context, c client.Client, obj client.Object, edit func(client.Object)) error {
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
		return err
	}
	old := obj.DeepCopyObject().(client.Object)
	edit(obj)
	return c.Patch(ctx, obj, client.MergeFrom(old), client.DryRunAll)
}

func TestWhoChangesAHostedCluster(t *testing.T) {
	e := people(t)
	spec := func(edit func(*v1.HostedClusterSpec)) func(client.Object) {
		return func(o client.Object) { edit(&o.(*v1.HostedCluster).Spec) }
	}
	owners := func(o client.Object) { o.SetOwnerReferences([]metav1.OwnerReference{stranger}) }
	hostname := spec(func(s *v1.HostedClusterSpec) { s.Endpoint.Hostname = "console.example.com" })
	for _, tc := range []struct {
		name, user string
		edit       func(client.Object)
		// refusedBy is the policy that must refuse. Empty: the change is allowed.
		refusedBy string
	}{
		{"an operator asks for a snapshot", "olga", func(o client.Object) { o.SetAnnotations(map[string]string{v1.AnnotationSnapshotNow: "1"}) }, ""},
		{"an operator changes the spec", "olga", spec(func(s *v1.HostedClusterSpec) { s.Paused = true }), specPolicy},
		{"an operator names an owner that does not exist", "olga", owners, lifetimePolicy},
		{"an operator takes the finalizer away", "olga", func(o client.Object) { o.SetFinalizers(nil) }, lifetimePolicy},
		{"an operator adds a finalizer", "olga", func(o client.Object) { o.SetFinalizers([]string{v1.Finalizer, "example.com/stay"}) }, lifetimePolicy},

		{"the cluster's administrator pauses it", "ann", spec(func(s *v1.HostedClusterSpec) { s.Paused = true }), ""},
		{"the cluster's administrator takes another host name", "ann", hostname, specPolicy},
		{"the cluster's administrator takes another address", "ann", spec(func(s *v1.HostedClusterSpec) { s.Endpoint.Address = "192.0.2.7" }), specPolicy},
		{"the cluster's administrator changes the kind of endpoint", "ann", spec(func(s *v1.HostedClusterSpec) { s.Endpoint.Type = v1.EndpointLoadBalancer }), specPolicy},
		{"the cluster's administrator allows a shared kernel", "ann", spec(func(s *v1.HostedClusterSpec) { s.Isolation.AllowSharedKernel = true }), specPolicy},
		{"the cluster's administrator names an owner that does not exist", "ann", owners, lifetimePolicy},
		{"the cluster's administrator takes the finalizer away", "ann", func(o client.Object) { o.SetFinalizers(nil) }, lifetimePolicy},

		{"an administrator of Cloister changes the host name", "ada", hostname, ""},
		{"an administrator of Cloister sets an owner", "ada", owners, ""},
		{"an administrator of Cloister takes the finalizer away", "ada", func(o client.Object) { o.SetFinalizers(nil) }, ""},

		{"the controller takes its finalizer away", policytest.Controller, func(o client.Object) { o.SetFinalizers(nil) }, ""},
		{"the controller names an owner", policytest.Controller, owners, lifetimePolicy},
		{"the garbage collector takes its finalizer away", garbage, func(o client.Object) { o.SetFinalizers(nil) }, ""},
		{"the garbage collector changes the owners", garbage, owners, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := change(t.Context(), e.As(t, tc.user), &v1.HostedCluster{ObjectMeta: policytest.Meta("", "demo")}, tc.edit)
			check(t, err, tc.refusedBy)
		})
	}
}

func TestWhoChangesANodePool(t *testing.T) {
	e := people(t)
	owners := func(o client.Object) { o.SetOwnerReferences([]metav1.OwnerReference{stranger}) }
	for _, tc := range []struct {
		name, user string
		edit       func(client.Object)
		refusedBy  string
	}{
		{"an operator scales", "olga", func(o client.Object) { o.(*v1.NodePool).Spec.Replicas = new(int32) }, ""},
		// Somebody who may delete the pool gains nothing by an owner.
		{"an operator sets an owner", "olga", owners, ""},
		{"an operator takes the finalizer away", "olga", func(o client.Object) { o.SetFinalizers(nil) }, lifetimePolicy},
		{"the cluster's administrator sets an owner", "ann", owners, ""},
		{"the cluster's administrator adds a finalizer", "ann", func(o client.Object) { o.SetFinalizers([]string{v1.Finalizer, "example.com/stay"}) }, lifetimePolicy},
		{"who may only patch names an owner that does not exist", "piet", owners, lifetimePolicy},
		{"who may only patch takes the finalizer away", "piet", func(o client.Object) { o.SetFinalizers(nil) }, lifetimePolicy},
		{"who may only patch sets a label", "piet", func(o client.Object) { o.SetLabels(map[string]string{"team": "a"}) }, ""},
		{"an administrator of Cloister takes the finalizer away", "ada", func(o client.Object) { o.SetFinalizers(nil) }, ""},
		{"the controller takes its finalizer away", policytest.Controller, func(o client.Object) { o.SetFinalizers(nil) }, ""},
		{"the garbage collector takes its finalizer away", garbage, func(o client.Object) { o.SetFinalizers(nil) }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := &v1.NodePool{ObjectMeta: policytest.Meta(v1.ControlPlaneNamespace("demo"), "workers")}
			check(t, change(t.Context(), e.As(t, tc.user), pool, tc.edit), tc.refusedBy)
		})
	}
}

func check(t *testing.T, err error, refusedBy string) {
	t.Helper()
	switch {
	case refusedBy == "" && err != nil:
		t.Errorf("refused: %v", err)
	case refusedBy != "" && !policytest.DeniedBy(err, refusedBy):
		t.Errorf("the policy %s did not refuse it. The answer was: %v", refusedBy, err)
	}
}
