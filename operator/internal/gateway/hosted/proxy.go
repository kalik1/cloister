package hosted

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apiserver/pkg/audit"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/klog/v2"

	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

// Forward sends a call to the hosted API server as the caller, in the group of the role, and streams the answer back
// as it comes.
func Forward(w http.ResponseWriter, r *http.Request, f Forwarding) {
	upgrade := f.Target.Upgrade != ""
	var transport http.RoundTripper = f.Conn.calls
	if upgrade {
		transport = f.Conn.sessions
	}
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		// Every write is sent on at once: a watch's events are small and far apart.
		FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL = &url.URL{Scheme: "https", Host: f.Conn.creds.host, Path: f.Target.Path, RawQuery: p.In.URL.RawQuery}
			p.Out.Host = ""
			p.Out.Trailer = nil
			p.Out.Header = forwardedHeaders(p.Out.Header, upgrade)
			p.Out.Header.Set("Impersonate-User", api.UserPrefix+f.Caller.GetName())
			p.Out.Header.Set("Impersonate-Group", f.Role.Group())
			if id := audit.GetAuditIDTruncated(p.In.Context()); id != "" {
				// The same in the gateway's log and in the hosted cluster's audit log.
				p.Out.Header.Set("Audit-Id", id)
			}
		},
		ModifyResponse: func(resp *http.Response) error { return f.checkAnswer(resp) },
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				// The caller went away: nobody reads an answer.
				return
			}
			if !errors.Is(err, errRedirect) {
				f.Connections.Invalidate(f.Conn)
			}
			klog.ErrorS(err, "Forwarding to a hosted API server", "cluster", f.Conn.Cluster)
			f.Fail(w, apierrors.NewServiceUnavailable(describe(f.Conn.Cluster, err)))
		},
	}
	defer func() {
		// ReverseProxy panics when it cannot finish an answer, so that the caller sees it cut. When it is the caller
		// who closed a watch, which happens all the time, that is no news for the log.
		if v := recover(); v != nil && (v != http.ErrAbortHandler || r.Context().Err() == nil) {
			panic(v)
		}
	}()
	proxy.ServeHTTP(w, r)
}

// Forwarding is one call to forward.
type Forwarding struct {
	Conn *Connection
	// Connections forgets Conn when it does not work.
	Connections *Connector
	Target      *Target
	Caller      user.Info
	Role        api.Role
	// Base is the path of the cluster's proxy in the gateway's API, where redirects are led back to.
	Base string
	// Fail writes an error as an API status.
	Fail func(http.ResponseWriter, error)
}

var (
	errUnauthorized = errors.New("the hosted API server did not accept the gateway's certificate")
	errRedirect     = errors.New("the hosted cluster answered with a redirect to another server")
)

func describe(cluster string, err error) string {
	switch {
	case errors.Is(err, errUnauthorized):
		return fmt.Sprintf("the API server of %s did not accept the gateway's certificate: its keys may have just changed. Try again", cluster)
	case errors.Is(err, errRedirect):
		return fmt.Sprintf("%s answered with a redirect to another server, which the gateway does not follow", cluster)
	}
	return fmt.Sprintf("the API server of %s does not answer: check that its control plane runs", cluster)
}

// checkAnswer looks at an answer before it goes to the caller.
func (f Forwarding) checkAnswer(resp *http.Response) error {
	if resp.StatusCode == http.StatusSwitchingProtocols {
		// A browser reads the headers of this answer too, cookies included, before the session starts.
		resp.Header.Del("Location")
		cleanAnswer(resp.Header)
		return nil
	}
	if resp.StatusCode == http.StatusUnauthorized {
		// Passed on, it would sign the person out of the console.
		if f.Target.Info.Subresource != "proxy" {
			return errUnauthorized
		}
		// An application behind the hosted API server refused, not the hosted API server.
		resp.StatusCode, resp.Status = http.StatusForbidden, "403 Forbidden"
	}
	if location := resp.Header.Get("Location"); location != "" {
		u, err := url.Parse(location)
		if err != nil || u.Host != "" || u.Scheme != "" || !strings.HasPrefix(u.Path, "/") {
			if resp.StatusCode >= 300 && resp.StatusCode < 400 {
				return errRedirect
			}
			resp.Header.Del("Location")
		} else {
			u.Path, u.RawPath = f.Base+u.Path, ""
			resp.Header.Set("Location", u.String())
		}
	}
	cleanAnswer(resp.Header)
	return nil
}
