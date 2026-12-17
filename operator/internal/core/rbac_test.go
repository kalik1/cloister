package core

import (
	"os"
	"regexp"
	"slices"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
	"github.com/kalik1/cloister/operator/internal/gateway/grants"
)

// templateLine is a line of a Helm template that is not YAML. The rules have none, so leaving them out is enough.
var templateLine = regexp.MustCompile(`(?m)^.*\{\{.*$\n?`)

// chartRules reads the rules of a ClusterRole from the chart's template.
func chartRules(t *testing.T, role string) []rbacv1.PolicyRule {
	t.Helper()
	raw, err := os.ReadFile("../../../charts/cloister/templates/controller-rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The comment at the top spans lines.
	text := regexp.MustCompile(`(?s)\{\{- /\*.*?\*/ -\}\}`).ReplaceAllString(string(raw), "")
	for _, doc := range regexp.MustCompile(`(?m)^---$`).Split(templateLine.ReplaceAllString(text, ""), -1) {
		r := &rbacv1.ClusterRole{}
		if err := yaml.Unmarshal([]byte(doc), r); err != nil {
			t.Fatalf("read the chart's roles: %v", err)
		}
		if r.Kind == "ClusterRole" && r.Name == role {
			if len(r.Rules) == 0 {
				t.Fatalf("the ClusterRole %s has no rules", role)
			}
			return r.Rules
		}
	}
	t.Fatalf("the chart has no ClusterRole %s", role)
	return nil
}

// covered applies Kubernetes' rule against escalation: each single right must be held.
func covered(held []rbacv1.PolicyRule, want rbacv1.PolicyRule) (missing string) {
	names := want.ResourceNames
	if len(names) == 0 {
		names = []string{""}
	}
	for _, g := range want.APIGroups {
		for _, res := range want.Resources {
			for _, verb := range want.Verbs {
				for _, name := range names {
					if !slices.ContainsFunc(held, func(h rbacv1.PolicyRule) bool {
						return slices.Contains(h.APIGroups, g) && slices.Contains(h.Resources, res) && slices.Contains(h.Verbs, verb) &&
							(len(h.ResourceNames) == 0 || slices.Contains(h.ResourceNames, name))
					}) {
						return verb + " " + res + "." + g
					}
				}
			}
		}
	}
	return ""
}

// Kubernetes lets the controller create a role only when it holds every right in it: a rule that is in the code and
// not in the chart would stop the clusters that need it.
func TestControllerHoldsWhatItGrants(t *testing.T) {
	wide := chartRules(t, "cloister-controller")
	inside := slices.Concat(wide, chartRules(t, "cloister-controller-namespace-core"))
	objs := slices.Concat(
		accessObjects("demo", api.RoleAdmin, []rbacv1.Subject{{Kind: rbacv1.UserKind, Name: "alice"}}),
		accessObjects("demo", api.RoleViewer, []rbacv1.Subject{{Kind: rbacv1.UserKind, Name: "bob"}}),
		grants.ControlPlaneNamespace("demo", v1.SystemNamespace),
		autoscalerObjects(testCluster(), "v1.36.2"),
	)
	if !slices.ContainsFunc(objs, func(o client.Object) bool { _, ok := o.(*rbacv1.ClusterRole); return ok }) {
		t.Fatal("no ClusterRole to check")
	}
	for _, o := range objs {
		held, rules := inside, []rbacv1.PolicyRule(nil)
		switch r := o.(type) {
		case *rbacv1.ClusterRole:
			held, rules = wide, r.Rules
		case *rbacv1.Role:
			rules = r.Rules
		}
		for _, rule := range rules {
			if missing := covered(held, rule); missing != "" {
				t.Errorf("%T %s: the controller cannot grant %q: add it to controller-rbac.yaml", o, o.GetName(), missing)
			}
		}
	}
}

func TestControllerHoldsNoWildcards(t *testing.T) {
	for _, role := range []string{"cloister-controller", "cloister-controller-namespace-core"} {
		for _, r := range chartRules(t, role) {
			if slices.Contains(r.Verbs, "*") || slices.Contains(r.Resources, "*") || slices.Contains(r.APIGroups, "*") || slices.Contains(r.Verbs, "escalate") {
				t.Errorf("%s: %+v", role, r)
			}
			if role == "cloister-controller" && slices.Contains(r.Resources, "secrets") {
				t.Errorf("%s may touch Secrets in every namespace", role)
			}
		}
	}
}

// People of spec.access must not see the cluster's keys, nor Cluster API's Machines change under their hands.
func TestAccessLeavesSecretsOut(t *testing.T) {
	for _, role := range []api.Role{api.RoleAdmin, api.RoleViewer} {
		for _, r := range accessRules(role) {
			if slices.Contains(r.Resources, "secrets") || slices.Contains(r.Resources, "pods/exec") {
				t.Errorf("%s: %+v", role, r)
			}
			if slices.Contains(r.Resources, "machines") && slices.Contains(r.Verbs, "delete") {
				t.Errorf("%s may delete Machines: there are annotations for it", role)
			}
		}
	}
}
