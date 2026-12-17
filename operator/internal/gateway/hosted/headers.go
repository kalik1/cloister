package hosted

import (
	"net/http"
	"strings"
)

// requestHeaders are the only headers of the caller that reach the hosted API server. Everything else stays here:
// Authorization, cookies, client certificates and X-Remote-* of proxies, Impersonate-*, and headers nobody has
// thought of yet.
var requestHeaders = []string{
	"Accept", "Accept-Encoding", "Accept-Language", "Content-Encoding", "Content-Type",
	"If-Match", "If-Modified-Since", "If-None-Match", "If-Unmodified-Since",
	"Kubectl-Command", "Kubectl-Session", "Range", "User-Agent",
	// The versions of the exec, attach and port-forward streams.
	"X-Stream-Protocol-Version",
}

// upgradeHeaders pass too when the call switches protocol.
var upgradeHeaders = []string{
	"Connection", "Upgrade", "Sec-Websocket-Extensions", "Sec-Websocket-Key", "Sec-Websocket-Version",
}

const websocketProtocol = "Sec-Websocket-Protocol"

// bearerProtocol starts the websocket subprotocol in which browsers send a token to Kubernetes.
const bearerProtocol = "base64url.bearer.authorization.k8s.io."

// forwardedHeaders returns what of the caller's headers goes to the hosted API server.
func forwardedHeaders(in http.Header, upgrade bool) http.Header {
	out := http.Header{}
	names := requestHeaders
	if upgrade {
		names = append(append([]string{}, requestHeaders...), upgradeHeaders...)
	}
	for _, name := range names {
		if v := in.Values(name); len(v) > 0 {
			out[http.CanonicalHeaderKey(name)] = append([]string(nil), v...)
		}
	}
	if upgrade {
		if protocols := withoutTokens(in.Values(websocketProtocol)); protocols != "" {
			out.Set(websocketProtocol, protocols)
		}
	}
	if out.Get("User-Agent") == "" {
		// Without one, Go would add its own.
		out.Set("User-Agent", "cloister-gateway")
	}
	return out
}

func withoutTokens(values []string) string {
	var keep []string
	for _, v := range values {
		for p := range strings.SplitSeq(v, ",") {
			if p = strings.TrimSpace(p); p != "" && !strings.HasPrefix(strings.ToLower(p), bearerProtocol) {
				keep = append(keep, p)
			}
		}
	}
	return strings.Join(keep, ", ")
}

// droppedAnswerHeaders would act on the console's own origin, where the answer arrives. The hosted cluster's people
// can make an answer (an application behind the pod proxy, an aggregated API); it must not set cookies, open the
// origin to other sites, ask the browser for a password, or change how the console is cached.
var droppedAnswerHeaders = []string{
	"Set-Cookie", "Www-Authenticate", "Proxy-Authenticate", "Strict-Transport-Security", "Alt-Svc", "Clear-Site-Data",
	"Service-Worker-Allowed", "Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Access-Control-Allow-Headers",
	"Access-Control-Allow-Methods", "Access-Control-Expose-Headers", "Access-Control-Max-Age", "Refresh",
	// The gateway's own server sets these two.
	"Cache-Control", "Audit-Id",
}

func cleanAnswer(h http.Header) {
	for _, name := range droppedAnswerHeaders {
		h.Del(name)
	}
	// A page of a hosted application, opened by its address, runs no script as the console.
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
}
