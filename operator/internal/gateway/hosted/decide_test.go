package hosted

import (
	"context"
	"errors"
	"slices"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

// rights answers like RBAC for one cluster, "demo". The verb "error" makes the check of update fail.
func rights(t *testing.T, verbs ...string) authorizer.Authorizer {
	return authorizer.AuthorizerFunc(func(_ context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
		if !a.IsResourceRequest() || a.GetAPIGroup() != api.GroupName || a.GetResource() != "hostedclusters" || a.GetSubresource() != "proxy" || a.GetNamespace() != "" {
			t.Errorf("unexpected review: %+v", a)
		}
		if a.GetVerb() == "update" && slices.Contains(verbs, "error") {
			return authorizer.DecisionNoOpinion, "", errors.New("the API server does not answer")
		}
		if a.GetName() == "demo" && slices.Contains(verbs, a.GetVerb()) {
			return authorizer.DecisionAllow, "", nil
		}
		return authorizer.DecisionNoOpinion, "", nil
	})
}

func TestDecide(t *testing.T) {
	viewer, admin := []string{"get"}, []string{"get", "create", "update", "patch", "delete"}
	const pods, secrets = "/api/v1/pods", "/api/v1/secrets"
	for _, tc := range []struct {
		name, cluster, method, path string
		verbs                       []string
		role                        api.Role
		check                       func(error) bool
	}{
		{"viewer reads", "demo", "GET", pods, viewer, api.RoleViewer, nil},
		{"viewer reads Secrets", "demo", "GET", secrets, viewer, "", apierrors.IsForbidden},
		{"viewer writes", "demo", "POST", pods, viewer, "", apierrors.IsForbidden},
		{"viewer of another cluster", "other", "GET", pods, viewer, "", apierrors.IsForbidden},
		{"administrator reads", "demo", "GET", pods, admin, api.RoleAdmin, nil},
		{"administrator reads Secrets", "demo", "GET", secrets, admin, api.RoleAdmin, nil},
		{"administrator writes", "demo", "DELETE", pods, admin, api.RoleAdmin, nil},
		{"administrator of another cluster", "other", "POST", pods, admin, "", apierrors.IsForbidden},
		{"only update reads", "demo", "GET", pods, []string{"update"}, "", apierrors.IsForbidden},
		{"create without update", "demo", "POST", pods, []string{"get", "create"}, "", apierrors.IsForbidden},
		{"patch without update", "demo", "PATCH", pods, []string{"get", "patch"}, "", apierrors.IsForbidden},
		{"no rights", "demo", "GET", pods, nil, "", apierrors.IsForbidden},
		{"the check fails", "demo", "GET", pods, []string{"get", "error"}, "", apierrors.IsServiceUnavailable},
		{"unknown method", "demo", "CONNECT", pods, admin, "", apierrors.IsMethodNotSupported},
		{"OPTIONS", "demo", "OPTIONS", pods, admin, "", apierrors.IsMethodNotSupported},
	} {
		r, p := newRequest(t, tc.method, tc.path)
		target, err := ParseTarget(r, p)
		if err != nil {
			t.Fatal(err)
		}
		role, err := Decide(context.Background(), rights(t, tc.verbs...), &user.DefaultInfo{Name: "ann"}, tc.cluster, tc.method, target)
		if role != tc.role || (tc.check == nil) != (err == nil) || (tc.check != nil && !tc.check(err)) {
			t.Errorf("%s: got %q, %v", tc.name, role, err)
		}
	}
}
