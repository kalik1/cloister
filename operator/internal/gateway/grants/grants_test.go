package grants

import (
	"slices"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

func TestGatewayReadsTwoSecretsOnly(t *testing.T) {
	for _, o := range ControlPlaneNamespace("demo", "cloister-system") {
		if o.GetNamespace() != "cloister-demo" || o.GetObjectKind().GroupVersionKind().Kind == "" {
			t.Errorf("%T: namespace %q, kind %q", o, o.GetNamespace(), o.GetObjectKind().GroupVersionKind().Kind)
		}
		role, ok := o.(*rbacv1.Role)
		if !ok {
			continue
		}
		if len(role.Rules) != 1 || !slices.Equal(role.Rules[0].Verbs, []string{"get"}) ||
			!slices.Equal(role.Rules[0].ResourceNames, []string{"demo-cp-admin-kubeconfig", "demo-cp-ca"}) {
			t.Errorf("rules %+v", role.Rules)
		}
	}
}

func TestHostedViewersCannotReachSecretsOrPods(t *testing.T) {
	for _, o := range Hosted() {
		switch o := o.(type) {
		case *rbacv1.ClusterRole:
			for _, rule := range o.Rules {
				for _, r := range rule.Resources {
					if slices.Contains([]string{"*", "secrets", "nodes/proxy", "pods/exec", "pods/proxy", "services/proxy"}, r) {
						t.Errorf("%s may use %s", o.Name, r)
					}
				}
				if !slices.Equal(rule.Verbs, []string{"get", "list", "watch"}) {
					t.Errorf("%s has the verbs %v", o.Name, rule.Verbs)
				}
			}
		case *rbacv1.ClusterRoleBinding:
			admins := o.Subjects[0].Name == "cloister:admins"
			if admins != (o.RoleRef.Name == "cluster-admin") {
				t.Errorf("%s gives %s to %s", o.Name, o.RoleRef.Name, o.Subjects[0].Name)
			}
		}
	}
}

func TestClusterRules(t *testing.T) {
	has := func(rules []rbacv1.PolicyRule, verb, subresource string) bool {
		return slices.ContainsFunc(rules, func(r rbacv1.PolicyRule) bool {
			if !slices.Equal(r.ResourceNames, []string{"demo"}) {
				t.Errorf("a rule is not for one cluster: %+v", r)
			}
			return slices.Contains(r.Verbs, verb) && slices.Contains(r.Resources, "hostedclusters/"+subresource)
		})
	}
	viewer, admin := ClusterRules("demo", api.RoleViewer), ClusterRules("demo", api.RoleAdmin)
	for _, tc := range []struct {
		verb, subresource string
		viewer            bool
	}{
		{"get", "proxy", true}, {"update", "proxy", false}, {"patch", "proxy", false}, {"delete", "proxy", false},
		// A reader's "create" is for the questions about self only: without "update" the gateway forwards no other POST.
		{"create", "proxy", true}, {"create", "kubeconfig", true},
		{"create", "viewerkubeconfig", true}, {"create", "adminkubeconfig", false}, {"create", "jointoken", false},
	} {
		if has(viewer, tc.verb, tc.subresource) != tc.viewer || !has(admin, tc.verb, tc.subresource) {
			t.Errorf("%s %s: viewer %v, admin %v", tc.verb, tc.subresource, has(viewer, tc.verb, tc.subresource), has(admin, tc.verb, tc.subresource))
		}
	}
}
