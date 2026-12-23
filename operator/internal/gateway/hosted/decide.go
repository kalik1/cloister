package hosted

import (
	"context"
	"fmt"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

// Decide says as whom a call to a hosted cluster is forwarded:
//
//	call                    without "update hostedclusters/proxy"    with it
//	GET, HEAD               viewer, if "get" is allowed              administrator, if "get" is allowed
//	a question about self   viewer, if "get" is allowed              administrator
//	any other method        refused                                  administrator
//
// Reading Secrets, sessions in pods (a GET, over WebSocket) and proxied applications need the administrator.
// A question about self is a POST that changes nothing (Target.asksAboutSelf). The management API server lets it
// through to the gateway only with "create hostedclusters/proxy", which the roles of readers have for this alone.
// The returned error is the API status to answer with.
func Decide(ctx context.Context, authz authorizer.Authorizer, caller user.Info, cluster, method string, t *Target) (api.Role, error) {
	read := false
	switch method {
	case http.MethodGet, http.MethodHead:
		read = true
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return "", apierrors.NewMethodNotSupported(proxyResource, method)
	}
	mayRead := func() error {
		allowed, err := Allowed(ctx, authz, caller, "get", cluster, api.SubresourceProxy)
		if err != nil {
			return err
		}
		if !allowed {
			return forbidden(cluster, fmt.Errorf("this needs the right to get %s", proxyResource))
		}
		return nil
	}
	if read {
		if err := mayRead(); err != nil {
			return "", err
		}
	}
	admin, err := Allowed(ctx, authz, caller, "update", cluster, api.SubresourceProxy)
	if err != nil {
		return "", err
	}
	if admin {
		return api.RoleAdmin, nil
	}
	if err := t.checkViewer(method); err != nil {
		return "", forbidden(cluster, fmt.Errorf("%w: this needs the right to update %s", err, proxyResource))
	}
	if !read {
		// The question about self: it is answered to those who may read.
		if err := mayRead(); err != nil {
			return "", err
		}
	}
	return api.RoleViewer, nil
}

var proxyResource = schema.GroupResource{Group: api.GroupName, Resource: api.ResourceClusters + "/" + api.SubresourceProxy}

func forbidden(cluster string, err error) error {
	return apierrors.NewForbidden(proxyResource, cluster, err)
}

// Allowed asks whether the caller has a verb on a subresource of a hosted cluster. An authorizer that cannot
// answer is an error, never a yes.
func Allowed(ctx context.Context, authz authorizer.Authorizer, caller user.Info, verb, cluster, subresource string) (bool, error) {
	decision, _, err := authz.Authorize(ctx, authorizer.AttributesRecord{
		User: caller, Verb: verb, APIGroup: api.GroupName, APIVersion: api.Version,
		Resource: api.ResourceClusters, Subresource: subresource, Name: cluster, ResourceRequest: true,
	})
	if decision == authorizer.DecisionAllow {
		return true, nil
	}
	if err != nil {
		return false, apierrors.NewServiceUnavailable("this cluster could not check your rights; try again")
	}
	return false, nil
}
