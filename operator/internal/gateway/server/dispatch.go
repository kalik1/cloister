package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kalik1/cloister/operator/internal/gateway/api"
	"github.com/kalik1/cloister/operator/internal/gateway/hosted"
	"github.com/kalik1/cloister/operator/internal/gateway/issue"
)

const (
	// maxRequestBody is far more than any body of the gateway's own requests. Forwarded bodies are the hosted API
	// server's to limit.
	maxRequestBody = 4 << 10
	// maxStreamsPerUser leaves room for a few console windows, which open a watch for each kind they show.
	maxStreamsPerUser = 300
)

// Dispatcher serves the calls that the server's filters authenticated and authorized.
type Dispatcher struct {
	// Reader reads the management cluster, without a cache.
	Reader client.Reader
	// Connector reaches the hosted clusters.
	Connector *hosted.Connector
	// Authorizer answers the checks that the filters cannot make: as whom to forward, which kubeconfig to issue.
	Authorizer authorizer.Authorizer
	// Namespace is the gateway's own, where the boot media are.
	Namespace string
	// Clock is the time source of what is issued.
	Clock clock.PassiveClock

	streams streams
}

// call is one call to a subresource.
type call struct {
	caller user.Info
	name   string
	rec    *record
	// info is the request as this server reads it.
	info *request.RequestInfo
}

func (d *Dispatcher) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	info, ok := request.RequestInfoFrom(r.Context())
	caller, known := request.UserFrom(r.Context())
	if !ok || !known {
		writeError(w, errors.New("the call has no user or no request info"))
		return
	}
	c := call{caller: caller, name: info.Name, info: info, rec: recordFrom(r.Context())}
	c.rec.describe(caller, info.Resource, info.Subresource, info.Name, info.Verb)

	served, ok := lookup(info)
	if !ok {
		writeError(w, notFound())
		return
	}
	if served.Name == api.SubresourceProxy {
		d.proxy(w, r, c)
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, apierrors.NewMethodNotSupported(schema.GroupResource{Group: api.GroupName, Resource: served.Resource + "/" + served.Name}, info.Verb))
		return
	}
	answer, err := d.issue(w, r, c, served.Name)
	if err != nil {
		c.rec.set("reason", reason(err))
		writeError(w, err)
		return
	}
	// What is issued is a credential: no cache may keep it.
	w.Header().Set("Cache-Control", "no-store")
	writeObject(w, http.StatusCreated, answer)
}

// lookup finds what a path asks for. Only the proxy has something after the subresource.
func lookup(info *request.RequestInfo) (api.Subresource, bool) {
	if !info.IsResourceRequest || info.APIGroup != api.GroupName || info.APIVersion != api.Version || info.Namespace != "" || info.Name == "" {
		return api.Subresource{}, false
	}
	served, ok := api.Lookup(info.Resource, info.Subresource)
	if !ok || (len(info.Parts) != 3 && served.Name != api.SubresourceProxy) {
		return api.Subresource{}, false
	}
	return served, true
}

// proxyBase is the path of a cluster's proxy.
func proxyBase(cluster string) string {
	return "/apis/" + api.GroupName + "/" + api.Version + "/" + api.ResourceClusters + "/" + cluster + "/" + api.SubresourceProxy
}

// targetOf reads the hosted part of a proxy call's path. The path must be written exactly as this server's own
// authorization read it: a doubled slash before the hosted part is refused, not guessed at.
func targetOf(r *http.Request, cluster string) (*hosted.Target, error) {
	rest, ok := strings.CutPrefix(r.URL.Path, proxyBase(cluster))
	if !ok {
		return nil, errors.New("the path is not written as expected; write it without empty parts")
	}
	return hosted.ParseTarget(r, rest)
}

func (d *Dispatcher) proxy(w http.ResponseWriter, r *http.Request, c call) {
	fail := func(err error) {
		c.rec.set("reason", reason(err))
		writeError(w, err)
	}
	target, err := targetOf(r, c.name)
	if err != nil {
		fail(apierrors.NewBadRequest(err.Error()))
		return
	}
	role, err := hosted.Decide(r.Context(), d.Authorizer, c.caller, c.name, r.Method, target)
	if err != nil {
		fail(err)
		return
	}
	c.rec.decide(decisionAllowed)
	c.rec.set("as", string(role))

	if target.LongRunning() {
		release, ok := d.streams.acquire(c.caller.GetName())
		if !ok {
			fail(apierrors.NewTooManyRequests(fmt.Sprintf("you have %d watches and sessions open through the gateway: close some", maxStreamsPerUser), 5))
			return
		}
		defer release()
	}
	conn, err := d.Connector.Get(r.Context(), c.name)
	if err != nil {
		fail(err)
		return
	}
	if target.LongRunning() {
		// It can last for hours: its line is written now, not at its end.
		c.rec.write(0)
	}
	hosted.Forward(w, r, hosted.Forwarding{
		Conn: conn, Connections: d.Connector, Target: target, Caller: c.caller, Role: role, Base: proxyBase(c.name), Fail: writeError,
	})
}

// issue makes a kubeconfig, a join token or a download link.
func (d *Dispatcher) issue(w http.ResponseWriter, r *http.Request, c call, subresource string) (any, error) {
	now := d.Clock.Now()
	switch subresource {
	case api.SubresourceKubeconfig:
		var req api.KubeconfigRequest
		if err := decode(w, r, &req); err != nil {
			return nil, err
		}
		return d.kubeconfig(r, c, req, now)
	case api.SubresourceJoinToken:
		var req api.JoinTokenRequest
		if err := decode(w, r, &req); err != nil {
			return nil, err
		}
		return d.joinToken(r, c, req, now)
	case api.SubresourceDownload:
		if err := decode(w, r, &struct{}{}); err != nil {
			return nil, err
		}
		c.rec.decide(decisionAllowed)
		resp, err := issue.Media(r.Context(), d.Reader, d.Namespace, c.name, now)
		if err != nil {
			return nil, err
		}
		c.rec.set("expiresAt", resp.ExpiresAt.UTC().Format(time.RFC3339))
		return resp, nil
	}
	return nil, notFound()
}

func (d *Dispatcher) kubeconfig(r *http.Request, c call, req api.KubeconfigRequest, now time.Time) (any, error) {
	role, err := issue.CheckRole(req.Role)
	if err != nil {
		return nil, err
	}
	c.rec.set("role", string(role))
	needed := api.SubresourceViewerKubeconfig
	if role == api.RoleAdmin {
		needed = api.SubresourceAdminKubeconfig
	}
	allowed, err := hosted.Allowed(r.Context(), d.Authorizer, c.caller, "create", c.name, needed)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, apierrors.NewForbidden(schema.GroupResource{Group: api.GroupName, Resource: api.ResourceClusters + "/" + needed}, c.name,
			fmt.Errorf("a kubeconfig with the role %s needs the right to create it", role))
	}
	c.rec.decide(decisionAllowed)

	hc, err := d.Connector.Cluster(r.Context(), c.name)
	if err != nil {
		return nil, err
	}
	caCert, caKey, err := d.Connector.CA(r.Context(), c.name)
	if err != nil {
		return nil, err
	}
	resp, serial, err := issue.Kubeconfig(hc, caCert, caKey, c.caller.GetName(), req, now)
	if err != nil {
		return nil, err
	}
	// The certificate's number, which is no secret, ties later calls in the hosted cluster's log to this line.
	c.rec.set("issued", serial)
	c.rec.set("expiresAt", resp.ExpiresAt.UTC().Format(time.RFC3339))
	return resp, nil
}

func (d *Dispatcher) joinToken(r *http.Request, c call, req api.JoinTokenRequest, now time.Time) (any, error) {
	c.rec.decide(decisionAllowed)
	hc, err := d.Connector.Cluster(r.Context(), c.name)
	if err != nil {
		return nil, err
	}
	caCert, _, err := d.Connector.CA(r.Context(), c.name)
	if err != nil {
		return nil, err
	}
	conn, err := d.Connector.Get(r.Context(), c.name)
	if err != nil {
		return nil, err
	}
	hostedClient, err := conn.Client()
	if err != nil {
		return nil, err
	}
	resp, tokenID, err := issue.JoinToken(r.Context(), hostedClient, hc, caCert, c.caller.GetName(), req, now)
	if err != nil {
		return nil, err
	}
	c.rec.set("issued", tokenID)
	c.rec.set("expiresAt", resp.ExpiresAt.UTC().Format(time.RFC3339))
	return resp, nil
}

// decode reads a small JSON body into v. An unknown field is refused: a misspelled ttlSeconds must not become the
// default lifetime.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return apierrors.NewRequestEntityTooLargeError(fmt.Sprintf("the body is limited to %d bytes", maxRequestBody))
	}
	if err != nil {
		return apierrors.NewBadRequest("the body could not be read")
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return apierrors.NewBadRequest(fmt.Sprintf("the body is not what this request takes: %v", err))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return apierrors.NewBadRequest("the body has more than one JSON value")
	}
	return nil
}

// reason is an error in one word or two for the audit log. Its message can quote the caller's input, so it stays out.
func reason(err error) string {
	return string(apierrors.ReasonForError(err))
}
