// Package hosted reaches the API servers of the hosted clusters: it decides as whom a call is forwarded, keeps the
// connections, and forwards.
package hosted

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/http/httpguts"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/endpoints/request"
)

// resolver reads a path as the hosted API server reads it: both use this code.
var resolver = &request.RequestInfoFactory{
	APIPrefixes:          sets.NewString("api", "apis"),
	GrouplessAPIPrefixes: sets.NewString("api"),
}

// Target is what a call asks of the hosted API server.
type Target struct {
	// Path at the hosted API server, checked: it starts with / and has no "." or ".." or empty part.
	Path string
	// Info is the path read as a Kubernetes request.
	Info *request.RequestInfo
	// Upgrade is the protocol the call wants to switch to, "" for a plain call.
	Upgrade string
}

// The protocols a call may switch to. Kubernetes uses no other; h2c, for one, would open a connection on which
// nothing is checked any more.
const (
	upgradeWebSocket = "websocket"
	upgradeSPDY      = "spdy/3.1"
)

// ParseTarget reads the part of the path after ".../proxy". It refuses a path that two servers could read in two
// ways, instead of cleaning it: what was authorized is then exactly what is forwarded.
func ParseTarget(r *http.Request, path string) (*Target, error) {
	path, err := checkPath(path)
	if err != nil {
		return nil, err
	}
	info, err := resolver.NewRequestInfo(&http.Request{Method: r.Method, URL: &url.URL{Path: path, RawQuery: r.URL.RawQuery}, Header: http.Header{}})
	if err != nil {
		return nil, fmt.Errorf("the path in the hosted cluster is not readable: %w", err)
	}
	upgrade, err := upgradeOf(r.Header)
	if err != nil {
		return nil, err
	}
	return &Target{Path: path, Info: info, Upgrade: upgrade}, nil
}

func checkPath(path string) (string, error) {
	if path == "" || path == "/" {
		return "/", nil
	}
	if path[0] != '/' {
		return "", errors.New("the path in the hosted cluster must start with /")
	}
	if strings.ContainsFunc(path, func(c rune) bool { return c < 0x20 || c == 0x7f || c == '\\' }) {
		return "", errors.New("the path in the hosted cluster has a control character or a backslash")
	}
	// One slash at the end is fine: servers answer /apis/ too.
	for _, part := range strings.Split(strings.TrimSuffix(path[1:], "/"), "/") {
		switch part {
		case "", ".", "..":
			return "", errors.New(`the path in the hosted cluster has an empty, "." or ".." part; write the path in full`)
		}
	}
	return path, nil
}

func upgradeOf(h http.Header) (string, error) {
	if !httpguts.HeaderValuesContainsToken(h["Connection"], "Upgrade") {
		return "", nil
	}
	values := h.Values("Upgrade")
	if len(values) == 1 {
		switch p := strings.ToLower(values[0]); p {
		case upgradeWebSocket, upgradeSPDY:
			return p, nil
		}
	}
	return "", errors.New("a call can switch to websocket or SPDY/3.1 only")
}

// LongRunning tells whether the call lasts as long as its user wants: a watch, followed logs, a session.
func (t *Target) LongRunning() bool {
	if t.Upgrade != "" || t.Info.Verb == "watch" || t.Info.Verb == "proxy" {
		return true
	}
	if !t.Info.IsResourceRequest {
		return false
	}
	switch t.Info.Subresource {
	case "exec", "attach", "portforward", "proxy", "log":
		return true
	}
	return false
}

// AuditPath is the path for the audit log. What follows a hosted pod's, Service's or node's proxy belongs to an
// application and may hold anything, a token too: it is left out.
func (t *Target) AuditPath() string {
	if t.Info.IsResourceRequest && t.Info.Subresource == "proxy" {
		if i := strings.Index(t.Path, "/proxy/"); i >= 0 {
			return t.Path[:i+len("/proxy")]
		}
	}
	if t.Info.Verb == "proxy" {
		return "/" + t.Info.APIPrefix + "/" + t.Info.APIVersion + "/proxy"
	}
	return t.Path
}

// asksAboutSelf tells the three calls that ask the hosted API server who the caller is and what the caller may do:
// a SelfSubjectAccessReview, a SelfSubjectRulesReview and a SelfSubjectReview. Kubernetes makes them a POST, and
// they store nothing: the answer is about the identity the gateway forwards as, so a reader learns a reader's
// rights. Headlamp sends one to check a sign-in, and "kubectl auth can-i" is one.
func (t *Target) asksAboutSelf(method string) bool {
	info := t.Info
	if method != http.MethodPost || t.Upgrade != "" || !info.IsResourceRequest || info.Verb != "create" ||
		info.Namespace != "" || info.Name != "" || info.Subresource != "" {
		return false
	}
	switch info.APIGroup {
	case "authorization.k8s.io":
		return info.Resource == "selfsubjectaccessreviews" || info.Resource == "selfsubjectrulesreviews"
	case "authentication.k8s.io":
		return info.Resource == "selfsubjectreviews"
	}
	return false
}

// checkViewer refuses what the read-only identity must never do. RBAC in the hosted cluster refuses it too (see
// grants.Hosted); this holds even if somebody there gives the viewers' group, or everybody, more.
func (t *Target) checkViewer(method string) error {
	if t.asksAboutSelf(method) {
		return nil
	}
	if method != http.MethodGet && method != http.MethodHead {
		return errors.New("a read-only user cannot change anything")
	}
	info := t.Info
	if info.Verb == "proxy" {
		return errors.New("a read-only user cannot reach nodes, pods or Services through the API server")
	}
	if t.Upgrade != "" && info.Verb != "watch" && (info.Resource != "pods" || info.Subresource != "log") {
		return errors.New("a read-only user cannot open a session")
	}
	if !info.IsResourceRequest {
		return nil
	}
	switch {
	case info.APIGroup == "" && info.Resource == "secrets":
		return errors.New("a read-only user cannot read Secrets")
	case info.Subresource == "exec", info.Subresource == "attach", info.Subresource == "portforward":
		return errors.New("a read-only user cannot open a session in a pod")
	case info.Subresource == "proxy":
		return errors.New("a read-only user cannot reach nodes, pods or Services through the API server")
	case info.APIGroup == "" && info.Resource == "nodes" && info.Subresource != "" && info.Subresource != "status":
		return errors.New("a read-only user cannot reach the kubelet")
	}
	return nil
}
