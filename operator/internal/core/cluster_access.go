package core

import (
	"context"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
	"github.com/kalik1/cloister/operator/internal/gateway/grants"
)

// accessRules are what spec.access gives in the control-plane namespace. Never Secrets: the keys are there.
func accessRules(role api.Role) []rbacv1.PolicyRule {
	read := []string{"get", "list", "watch"}
	rules := []rbacv1.PolicyRule{
		{APIGroups: []string{v1.GroupVersion.Group}, Resources: []string{"nodepools"}, Verbs: read},
		{APIGroups: []string{"cluster.x-k8s.io"}, Resources: []string{"machines", "machinedeployments"}, Verbs: read},
		{APIGroups: []string{"infrastructure.cloister.magesgate.com"}, Resources: []string{"cloistermachines"}, Verbs: read},
		{APIGroups: []string{""}, Resources: []string{"pods", "events", "resourcequotas"}, Verbs: read},
		{APIGroups: []string{"events.k8s.io"}, Resources: []string{"events"}, Verbs: read},
	}
	if role == api.RoleAdmin {
		rules = append(rules,
			rbacv1.PolicyRule{APIGroups: []string{v1.GroupVersion.Group}, Resources: []string{"nodepools", "nodepools/scale"}, Verbs: []string{"create", "update", "patch", "delete"}},
			rbacv1.PolicyRule{APIGroups: []string{"cluster.x-k8s.io"}, Resources: []string{"machines"}, Verbs: []string{"delete"}},
			rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods/log"}, Verbs: []string{"get"}},
		)
	}
	return rules
}

// applyAccess gives the people of spec.access their rights on this cluster, and takes back what was removed.
func (r *clusterRun) applyAccess(ctx context.Context) error {
	for role, subjects := range map[api.Role][]rbacv1.Subject{api.RoleAdmin: r.hc.Spec.Access.Admins, api.RoleViewer: r.hc.Spec.Access.Viewers} {
		objs := accessObjects(r.hc.Name, role, subjects)
		if len(subjects) > 0 {
			if err := apply(ctx, r.Client, objs...); err != nil {
				return err
			}
			continue
		}
		for _, o := range objs {
			if _, err := deleteAndCheck(ctx, r.Client, o); err != nil {
				return err
			}
		}
	}
	return nil
}

func accessObjects(cluster string, role api.Role, subjects []rbacv1.Subject) []client.Object {
	name := "cloister-" + cluster + "-" + string(role)
	labels := clusterLabels(cluster, "")
	normal := make([]rbacv1.Subject, 0, len(subjects))
	for _, s := range subjects {
		// The API server fills the group in: without it here, each apply would look like a change.
		if s.APIGroup == "" && s.Kind != rbacv1.ServiceAccountKind {
			s.APIGroup = rbacv1.GroupName
		}
		normal = append(normal, s)
	}
	wide := append([]rbacv1.PolicyRule{{
		APIGroups: []string{v1.GroupVersion.Group}, Resources: []string{"hostedclusters"}, ResourceNames: []string{cluster}, Verbs: []string{"get"},
	}}, grants.ClusterRules(cluster, role)...)
	out := []client.Object{
		&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}, Rules: wide},
		&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
			RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: name}, Subjects: normal},
	}
	cp := v1.ControlPlaneNamespace(cluster)
	short := "cloister-access-" + string(role)
	return append(out,
		&rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: short, Namespace: cp, Labels: labels}, Rules: accessRules(role)},
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: short, Namespace: cp, Labels: labels},
			RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: short}, Subjects: normal},
	)
}
