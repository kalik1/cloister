package server

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"k8s.io/apiserver/pkg/audit"
	"k8s.io/apiserver/pkg/authentication/authenticator"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/endpoints/responsewriter"

	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

// The decisions an audit line can have.
const (
	decisionAllowed         = "allowed"
	decisionDenied          = "denied"
	decisionUnauthenticated = "unauthenticated"
)

// maxAuditPath bounds one line of the log.
const maxAuditPath = 512

// record is the audit trail of one call. Each step of the server fills in what it knows; the line is written once:
// at the end of the call, or when a call that can last for hours is let through.
//
// It never holds a query, a header or a body: a token can be in any of them.
type record struct {
	logger  *slog.Logger
	started time.Time

	mu       sync.Mutex
	written  bool
	decision string
	attrs    map[string]string
}

// The order of the fields in a line.
var auditFields = []string{"user", "resource", "cluster", "media", "verb", "method", "path", "hostedVerb", "as", "upgrade", "role", "issued", "expiresAt", "reason", "auditID"}

func (r *record) set(key, value string) {
	if r == nil || value == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attrs[key] = value
}

func (r *record) decide(decision string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.decision = decision
}

// write logs the line, unless it was logged already. status 0 is a call that goes on.
func (r *record) write(status int) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.written {
		return
	}
	r.written = true
	args := make([]any, 0, 2*len(auditFields)+6)
	args = append(args, "decision", r.decision)
	for _, key := range auditFields {
		if v := r.attrs[key]; v != "" {
			args = append(args, key, v)
		}
	}
	if status == 0 {
		args = append(args, "streaming", true)
	} else {
		args = append(args, "status", status, "ms", time.Since(r.started).Milliseconds())
	}
	r.logger.Info("gateway request", args...)
}

type recordKey struct{}

func recordFrom(ctx context.Context) *record {
	r, _ := ctx.Value(recordKey{}).(*record)
	return r
}

// withAudit wraps the whole server, so that a call that is refused on the way in has its line too. Discovery and
// health checks come every few seconds and have none.
func withAudit(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isCall(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		rec := &record{logger: logger, started: time.Now(), decision: decisionUnauthenticated, attrs: map[string]string{"method": r.Method}}
		sw := &statusWriter{ResponseWriter: w}
		// Deferred: a call whose connection breaks ends in a panic that the server handles.
		defer func() { rec.write(sw.code()) }()
		r = r.WithContext(context.WithValue(r.Context(), recordKey{}, rec))
		// The generic server logs RequestURI when a call breaks. What is served comes from URL.
		r.RequestURI = loggableURI(r.URL.Path)
		next.ServeHTTP(responsewriter.WrapForHTTP1Or2(sw), r)
	})
}

// loggableURI is a call's path without its query, and without what belongs to an application behind a hosted proxy.
func loggableURI(path string) string {
	const proxy = "/" + api.SubresourceProxy + "/"
	if own := strings.Index(path, proxy); own >= 0 {
		if app := strings.Index(path[own+len(proxy)-1:], proxy); app >= 0 {
			return path[:own+len(proxy)-1+app+len(proxy)-1]
		}
	}
	return path
}

func isCall(path string) bool {
	const prefix = "/apis/" + api.GroupName + "/" + api.Version + "/"
	return len(path) > len(prefix) && path[:len(prefix)] == prefix
}

type statusWriter struct {
	http.ResponseWriter
	mu     sync.Mutex
	status int
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) WriteHeader(code int) {
	w.mu.Lock()
	// 1xx answers come before the real one.
	if w.status < 200 {
		w.status = code
	}
	w.mu.Unlock()
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) code() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// auditAuthenticator notes who calls.
func auditAuthenticator(next authenticator.Request) authenticator.Request {
	return authenticator.RequestFunc(func(r *http.Request) (*authenticator.Response, bool, error) {
		resp, ok, err := next.AuthenticateRequest(r)
		if ok && err == nil {
			rec := recordFrom(r.Context())
			rec.set("user", resp.User.GetName())
			rec.set("auditID", audit.GetAuditIDTruncated(r.Context()))
			rec.target(r)
			// Authenticated. Until something allows the call, it is denied.
			rec.decide(decisionDenied)
		}
		return resp, ok, err
	})
}

// auditAuthorizer notes what the server's own check was about.
func auditAuthorizer(next authorizer.Authorizer) authorizer.Authorizer {
	return authorizer.AuthorizerFunc(func(ctx context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
		decision, reason, err := next.Authorize(ctx, a)
		rec := recordFrom(ctx)
		if a.GetAPIGroup() == api.GroupName {
			rec.describe(a.GetUser(), a.GetResource(), a.GetSubresource(), a.GetName(), a.GetVerb())
		}
		return decision, reason, err
	})
}

func (r *record) describe(caller user.Info, resource, subresource, name, verb string) {
	if r == nil {
		return
	}
	if caller != nil {
		r.set("user", caller.GetName())
	}
	r.set("resource", resource+"/"+subresource)
	if resource == api.ResourceMedia {
		r.set("media", name)
	} else {
		r.set("cluster", name)
	}
	r.set("verb", verb)
}

// target notes what a forwarded call asks of the hosted cluster. A path that cannot be read is not noted.
func (r *record) target(req *http.Request) {
	info, ok := request.RequestInfoFrom(req.Context())
	if r == nil || !ok {
		return
	}
	if served, ok := lookup(info); !ok || served.Name != api.SubresourceProxy {
		return
	}
	target, err := targetOf(req, info.Name)
	if err != nil {
		return
	}
	r.set("hostedVerb", target.Info.Verb)
	r.set("upgrade", target.Upgrade)
	path := target.AuditPath()

	if len(path) > maxAuditPath {
		path = path[:maxAuditPath] + "..."
	}
	r.set("path", path)
}
