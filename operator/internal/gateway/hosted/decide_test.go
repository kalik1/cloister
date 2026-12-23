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
	const rules, access, self = "/apis/authorization.k8s.io/v1/selfsubjectrulesreviews", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", "/apis/authentication.k8s.io/v1/selfsubjectreviews"
	reader := []string{"get", "create"}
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
		// Who am I, and what may I do: a POST that changes nothing. Headlamp's sign-in and "kubectl auth can-i" send it.
		{"reader asks for their rules", "demo", "POST", rules, reader, api.RoleViewer, nil},
		{"reader asks for one right", "demo", "POST", access, reader, api.RoleViewer, nil},
		{"reader asks who they are", "demo", "POST", self, reader, api.RoleViewer, nil},
		{"administrator asks for their rules", "demo", "POST", rules, admin, api.RoleAdmin, nil},
		{"create alone asks", "demo", "POST", rules, []string{"create"}, "", apierrors.IsForbidden},
		{"reader of another cluster asks", "other", "POST", rules, reader, "", apierrors.IsForbidden},
		{"reader asks about somebody else", "demo", "POST", "/apis/authorization.k8s.io/v1/subjectaccessreviews", reader, "", apierrors.IsForbidden},
		{"reader asks about a namespace's rights of others", "demo", "POST", "/apis/authorization.k8s.io/v1/namespaces/default/localsubjectaccessreviews", reader, "", apierrors.IsForbidden},
		{"reader asks for a token", "demo", "POST", "/apis/authentication.k8s.io/v1/tokenreviews", reader, "", apierrors.IsForbidden},
		{"reader changes a review that has a name", "demo", "PUT", rules + "/x", reader, "", apierrors.IsForbidden},
		{"reader deletes reviews", "demo", "DELETE", rules, reader, "", apierrors.IsForbidden},
		{"reader posts to a core kind of that name", "demo", "POST", "/api/v1/selfsubjectrulesreviews", reader, "", apierrors.IsForbidden},
		{"reader posts to a namespaced kind of that name", "demo", "POST", "/apis/authorization.k8s.io/v1/namespaces/default/selfsubjectrulesreviews", reader, "", apierrors.IsForbidden},
		{"reader posts under a review", "demo", "POST", rules + "/x/status", reader, "", apierrors.IsForbidden},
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
