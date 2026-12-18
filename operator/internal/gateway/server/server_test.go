package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/clientcmd"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func TestOnlyTheAPIServerMayCall(t *testing.T) {
	e := start(t)
	otherCA := newCA(t, "another-ca")
	path := demoProxy + "/api/v1/pods"
	remote := []string{"X-Remote-User", "ada", "X-Remote-Group", "system:masters"}
	for _, tc := range []struct {
		name   string
		certs  []tls.Certificate
		header []string
	}{
		{"no certificate", nil, remote},
		{"a certificate of another CA", []tls.Certificate{otherCA.client(t, "front-proxy-client")}, remote},
		{"a certificate of the CA with another name", []tls.Certificate{e.fpCA.client(t, "somebody")}, remote},
		{"a bearer token", nil, []string{"Authorization", "Bearer token"}},
		{"nobody named", []tls.Certificate{e.frontProxy(t)}, nil},
	} {
		if got := e.do(t, e.client(tc.certs...), "GET", path, "", tc.header...); got.status != http.StatusUnauthorized {
			t.Errorf("%s: got %d", tc.name, got.status)
		}
	}
	for _, p := range []string{"/apis/gateway.cloister.magesgate.com", base, "/metrics", "/"} {
		if got := e.do(t, e.client(), "GET", p, ""); got.status != http.StatusUnauthorized {
			t.Errorf("%s answers %d without a user", p, got.status)
		}
	}
	if n := e.hosted.count(); n != 0 {
		t.Errorf("%d calls reached the hosted cluster", n)
	}
	if !strings.Contains(e.audit.String(), `"decision":"unauthenticated"`) {
		t.Error("the refused calls are not in the audit log")
	}
}

func TestDiscovery(t *testing.T) {
	e := start(t)
	got := e.as(t, "vera", "GET", base, "")
	var list metav1.APIResourceList
	if err := json.Unmarshal([]byte(got.body), &list); err != nil || got.status != http.StatusOK {
		t.Fatalf("%d %v", got.status, err)
	}
	var names []string
	for _, r := range list.APIResources {
		names = append(names, r.Name)
		if r.Namespaced {
			t.Errorf("%s is namespaced", r.Name)
		}
	}
	if want := []string{"hostedclusters/proxy", "hostedclusters/kubeconfig", "hostedclusters/jointoken", "bootmedia/download"}; !slices.Equal(names, want) {
		t.Errorf("got %v", names)
	}
}

func TestProxyIdentity(t *testing.T) {
	e := start(t)
	for _, tc := range []struct {
		user, method, path string
		status             int
		group              string
	}{
		{"vera", "GET", "/api/v1/pods", 200, "cloister:viewers"},
		{"ada", "GET", "/api/v1/pods", 200, "cloister:admins"},
		{"ada", "GET", "/api/v1/secrets", 200, "cloister:admins"},
		{"ada", "POST", "/api/v1/namespaces/a/pods", 200, "cloister:admins"},
		{"ada", "PATCH", "/api/v1/namespaces/a/pods/p", 200, "cloister:admins"},
		{"ada", "DELETE", "/api/v1/namespaces/a/pods/p", 200, "cloister:admins"},
		{"vera", "GET", "/api/v1/secrets", 403, ""},
		{"vera", "GET", "/api/v1/namespaces/a/pods/p/proxy/", 403, ""},
		{"vera", "GET", "/api/v1/nodes/n/proxy/pods", 403, ""},
		{"vera", "POST", "/api/v1/namespaces/a/pods", 403, ""},
		{"carl", "POST", "/api/v1/namespaces/a/pods", 403, ""},
		{"eve", "GET", "/api/v1/pods", 403, ""},
	} {
		before := e.hosted.count()
		got := e.as(t, tc.user, tc.method, demoProxy+tc.path+"?limit=5", "{}")
		if got.status != tc.status {
			t.Errorf("%s %s %s: got %d %s", tc.user, tc.method, tc.path, got.status, got.body)
			continue
		}
		if tc.status != 200 {
			if e.hosted.count() != before {
				t.Errorf("%s %s %s: refused, but it reached the hosted cluster", tc.user, tc.method, tc.path)
			}
			continue
		}
		s := e.hosted.last(t)
		if s.Method != tc.method || s.Path != tc.path || s.Query != "limit=5" || s.Proto != "HTTP/2.0" ||
			!slices.Equal(s.Header["Impersonate-User"], []string{"cloister:" + tc.user}) || !slices.Equal(s.Header["Impersonate-Group"], []string{tc.group}) {
			t.Errorf("%s %s %s: arrived as %+v", tc.user, tc.method, tc.path, s)
		}
	}
}

func TestPathTraversal(t *testing.T) {
	e := start(t)
	for _, path := range []string{
		demoProxy + "/../../other/proxy/api/v1/secrets",
		demoProxy + "/api/v1/pods/../secrets",
		demoProxy + "//api/v1/secrets",
		demoProxy + "/api/v1//secrets",
		base + "//hostedclusters/demo/proxy/api/v1/pods",
		base + "/hostedclusters//demo/proxy/api/v1/pods",
		base + "/hostedclusters/demo//proxy/api/v1/pods",
		base + "/hostedclusters/demo/proxy/api/v1/namespaces/a/../../secrets",
		base + "/namespaces/x/hostedclusters/demo/proxy/api/v1/pods",
		base + "/hostedclusters/demo/proxyx/api",
		base + "/hostedclusters/demo",
		base + "/hostedclusters",
		base + "/hostedclusters/demo/kubeconfig/extra",
	} {
		for _, user := range []string{"vera", "ada"} {
			if got := e.as(t, user, "GET", path, ""); got.status < 400 || got.status >= 500 {
				t.Errorf("%s GET %s: got %d", user, path, got.status)
			}
		}
	}
	if n := e.hosted.count(); n != 0 {
		t.Errorf("%d calls reached the hosted cluster, the last is %+v", n, e.hosted.last(t))
	}
}

func TestHeadersAreStripped(t *testing.T) {
	e := start(t)
	got := e.as(t, "vera", "GET", demoProxy+"/api/v1/pods", "",
		"Authorization", "Bearer caller-token", "Cookie", "session=caller-cookie", "Proxy-Authorization", "Basic x",
		"X-Remote-Extra-Scopes", "x", "X-Forwarded-For", "192.0.2.66", "Forwarded", "for=192.0.2.66", "X-Custom", "x",
		"Connection", "Accept", "Accept", "application/json;as=Table", "If-None-Match", "abc")
	if got.status != 200 {
		t.Fatalf("%d %s", got.status, got.body)
	}
	s := e.hosted.last(t)
	var names []string
	for name := range s.Header {
		names = append(names, name)
	}
	slices.Sort(names)
	// Accept was named by Connection, so it belongs to the connection, not to the call.
	if want := []string{"Accept-Encoding", "Audit-Id", "If-None-Match", "Impersonate-Group", "Impersonate-User", "User-Agent"}; !slices.Equal(names, want) {
		t.Errorf("the hosted API server got the headers %v", names)
	}
}

// The API server's own filters read Impersonate-* before the gateway's code: they are checked as a right of the
// caller, and never reach the hosted cluster.
func TestImpersonationHeadersAreNotForwarded(t *testing.T) {
	e := start(t)
	got := e.as(t, "ada", "GET", demoProxy+"/api/v1/pods", "", "Impersonate-User", "system:admin", "Impersonate-Group", "system:masters")
	if got.status != http.StatusForbidden || e.hosted.count() != 0 {
		t.Errorf("got %d, %d calls arrived", got.status, e.hosted.count())
	}
}

func TestAnswers(t *testing.T) {
	e := start(t)
	app := e.as(t, "ada", "GET", demoProxy+"/api/v1/namespaces/a/services/s/proxy/login", "")
	if app.status != http.StatusForbidden || app.header.Get("Set-Cookie") != "" || app.header.Get("Www-Authenticate") != "" ||
		app.header.Get("Access-Control-Allow-Origin") != "" || app.header.Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("an application's answer came as %d with %v", app.status, app.header)
	}
	if got := e.as(t, "ada", "GET", demoProxy+"/redirect/here", ""); got.status != 301 || got.header.Get("Location") != demoProxy+"/api/v1/nodes?limit=1" {
		t.Errorf("a redirect inside: %d %s", got.status, got.header.Get("Location"))
	}
	if got := e.as(t, "ada", "GET", demoProxy+"/redirect/away", ""); got.status != 503 || got.header.Get("Location") != "" {
		t.Errorf("a redirect away: %d %s", got.status, got.header.Get("Location"))
	}
	const behind = demoProxy + "/api/v1/namespaces/a/services/s/proxy"
	if got := e.as(t, "ada", "GET", behind+"/shop/cart", ""); got.status != 302 || got.header.Get("Location") != behind+"/login?next=cart" {
		t.Errorf("a redirect to a page beside: %d %s", got.status, got.header.Get("Location"))
	}
	if got := e.as(t, "ada", "GET", behind+"/out", ""); got.status != 302 || got.header.Get("Location") != demoProxy+"/version" {
		t.Errorf("a redirect above the hosted cluster: %d %s", got.status, got.header.Get("Location"))
	}
	// A 401 would sign the person out of the console.
	if got := e.as(t, "ada", "GET", demoProxy+"/unauthorized", ""); got.status != 503 || got.header.Get("Www-Authenticate") != "" {
		t.Errorf("unauthorized: %d %v", got.status, got.header)
	}
	if got := e.as(t, "ada", "GET", base+"/hostedclusters/gone/proxy/version", ""); got.status != 404 {
		t.Errorf("a cluster that does not exist: %d", got.status)
	}
	if got := e.as(t, "ada", "GET", base+"/hostedclusters/down/proxy/version", ""); got.status != 503 || !strings.Contains(got.body, "not ready yet") {
		t.Errorf("a cluster without a control plane: %d %s", got.status, got.body)
	}
}

func TestWatchIsNotBuffered(t *testing.T) {
	e := start(t)
	c := e.client(e.frontProxy(t))
	c.Timeout = 0
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.url+demoProxy+"/api/v1/pods?watch=true", nil)
	req.Header.Set("X-Remote-User", "vera")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	lines := bufio.NewReader(resp.Body)
	for i := range 3 {
		want := fmt.Sprintf(`{"n":%d}`, i)
		select {
		case e.hosted.events <- want:
		case <-ctx.Done():
			t.Fatal("the watch is not open")
		}
		// The next event is sent only after this one arrived: anything that waits for more would hang here.
		if got, err := lines.ReadString('\n'); err != nil || strings.TrimSpace(got) != want {
			t.Fatalf("got %q, %v", got, err)
		}
	}
	if !strings.Contains(e.audit.String(), `"hostedVerb":"watch"`) || !strings.Contains(e.audit.String(), `"streaming":true`) {
		t.Errorf("the open watch is not in the audit log: %s", e.audit)
	}
}

func TestWebSocketSession(t *testing.T) {
	e := start(t)
	dialer := websocket.Dialer{TLSClientConfig: e.tls(e.frontProxy(t)), HandshakeTimeout: 10 * time.Second,
		Subprotocols: []string{"base64url.bearer.authorization.k8s.io.Y2FsbGVyLXRva2Vu", "v5.channel.k8s.io"}}
	url := "wss://" + e.address + demoProxy + "/api/v1/namespaces/a/pods/p/exec?command=sh&stdin=true"
	_, resp, err := dialer.Dial(url, http.Header{"X-Remote-User": {"vera"}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden || e.hosted.count() != 0 {
		t.Fatalf("a read-only user got a session: %v %v", resp, err)
	}

	conn, resp, err := dialer.Dial(url, http.Header{"X-Remote-User": {"ada"}, "Cookie": {"a=b"}, "Origin": {"https://console.example"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if h := resp.Header; h.Get("Set-Cookie") != "" || h.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("the answer that opens the session brings headers of the hosted cluster to the console: %v", h)
	}
	if conn.Subprotocol() != "v5.channel.k8s.io" {
		t.Errorf("subprotocol %q", conn.Subprotocol())
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for _, want := range []string{"one", "two"} {
		if err := conn.WriteMessage(websocket.BinaryMessage, []byte(want)); err != nil {
			t.Fatal(err)
		}
		if _, got, err := conn.ReadMessage(); err != nil || string(got) != want {
			t.Fatalf("got %q, %v", got, err)
		}
	}
	s := e.hosted.last(t)
	if s.Header.Get("Sec-Websocket-Protocol") != "v5.channel.k8s.io" || s.Header.Get("Cookie") != "" || s.Header.Get("Origin") != "" ||
		s.Header.Get("Impersonate-Group") != "cloister:admins" || s.Query != "command=sh&stdin=true" {
		t.Errorf("the session arrived as %+v", s)
	}
}

func TestSPDYSession(t *testing.T) {
	e := start(t)
	conn, err := tls.Dial("tcp", e.address, e.tls(e.frontProxy(t)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = fmt.Fprintf(conn, "POST %s/api/v1/namespaces/a/pods/p/exec?command=sh HTTP/1.1\r\nHost: %s\r\nX-Remote-User: ada\r\nConnection: Upgrade\r\nUpgrade: SPDY/3.1\r\nX-Stream-Protocol-Version: v4.channel.k8s.io\r\nContent-Length: 0\r\n\r\n", demoProxy, serviceName)
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("X-Stream-Protocol-Version") != "v4.channel.k8s.io" {
		t.Fatalf("got %d %v", resp.StatusCode, resp.Header)
	}
	if h := resp.Header; h.Get("Set-Cookie") != "" || h.Get("Location") != "" {
		t.Errorf("the answer that opens the session brings headers of the hosted cluster to the console: %v", h)
	}
	_, _ = io.WriteString(conn, "bytes")
	got := make([]byte, 5)
	if _, err := io.ReadFull(r, got); err != nil || string(got) != "bytes" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestIssue(t *testing.T) {
	e := start(t)
	for _, tc := range []struct {
		name, user, path, body string
		status                 int
	}{
		{"viewer kubeconfig", "olga", "/kubeconfig", `{"role":"viewer"}`, 201},
		{"viewer by default", "olga", "/kubeconfig", ``, 201},
		{"administrator kubeconfig without the right", "olga", "/kubeconfig", `{"role":"admin"}`, 403},
		{"administrator kubeconfig", "ada", "/kubeconfig", `{"role":"admin","ttlSeconds":600}`, 201},
		{"no right at all", "vera", "/kubeconfig", `{}`, 403},
		{"misspelled field", "ada", "/kubeconfig", `{"ttl":600}`, 400},
		{"too short", "ada", "/kubeconfig", `{"ttlSeconds":5}`, 400},
		{"unknown role", "ada", "/kubeconfig", `{"role":"root"}`, 400},
		{"two values", "ada", "/kubeconfig", `{} {}`, 400},
		{"large body", "ada", "/kubeconfig", `{"role":"` + strings.Repeat("a", 5000) + `"}`, 413},
		{"join token", "ada", "/jointoken", `{"ttlSeconds":600}`, 201},
		{"join token without the right", "olga", "/jointoken", `{}`, 403},
	} {
		got := e.as(t, tc.user, "POST", base+"/hostedclusters/demo"+tc.path, tc.body)
		if got.status != tc.status {
			t.Errorf("%s: got %d %s", tc.name, got.status, got.body)
		}
		if got.status == 201 && got.header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: a cache may keep it: %v", tc.name, got.header)
		}
	}
	if got := e.as(t, "ada", "PUT", base+"/hostedclusters/demo/kubeconfig", "{}"); got.status != http.StatusMethodNotAllowed {
		t.Errorf("PUT: got %d", got.status)
	}
	if got := e.as(t, "ada", "POST", base+"/bootmedia/none/download", "{}"); got.status != http.StatusNotFound {
		t.Errorf("boot media: got %d", got.status)
	}
}

func TestIssuedKubeconfigSignsIn(t *testing.T) {
	e := start(t)
	got := e.as(t, "olga", "POST", base+"/hostedclusters/demo/kubeconfig", `{}`)
	var resp struct{ Kubeconfig string }
	if err := json.Unmarshal([]byte(got.body), &resp); err != nil {
		t.Fatal(err)
	}
	config, err := clientcmd.RESTConfigFromKubeConfig([]byte(resp.Kubeconfig))
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(config.CertData, config.KeyData)
	if err != nil {
		t.Fatal(err)
	}
	// The hosted API server accepts certificates of its own CA only.
	c := e.hosted.Client()
	tr := c.Transport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{pair}} //nolint:gosec // the server's side is not under test
	answer, err := (&http.Client{Transport: tr}).Get(e.hosted.URL + "/version")
	if err != nil {
		t.Fatal(err)
	}
	_ = answer.Body.Close()
	if cn := pair.Leaf.Subject; cn.CommonName != "cloister:olga" || !slices.Equal(cn.Organization, []string{"cloister:viewers"}) {
		t.Errorf("signed in as %v", cn)
	}
}

// The audit log has a line for every call, and nothing that lets anybody in.
func TestAuditLog(t *testing.T) {
	e := start(t)
	e.as(t, "ada", "GET", demoProxy+"/api/v1/pods?token=query-secret", "", "Authorization", "Bearer header-secret")
	e.as(t, "vera", "GET", demoProxy+"/api/v1/secrets", "")
	e.as(t, "eve", "DELETE", demoProxy+"/api/v1/nodes/n", "")
	e.as(t, "ada", "GET", demoProxy+"/api/v1/namespaces/a/pods/p/proxy/path-secret", "")
	e.as(t, "ada", "POST", demoProxy+"/api/v1/namespaces/a/configmaps", `{"data":"body-secret"}`)
	kubeconfig := e.as(t, "ada", "POST", base+"/hostedclusters/demo/kubeconfig", `{"role":"admin"}`)
	join := e.as(t, "ada", "POST", base+"/hostedclusters/demo/jointoken", `{}`)
	var token struct{ Command string }
	_ = json.Unmarshal([]byte(join.body), &token)
	fields := strings.Fields(token.Command)
	if len(fields) < 5 || kubeconfig.status != 201 {
		t.Fatalf("nothing was issued: %d %d", kubeconfig.status, join.status)
	}

	log := e.audit.String()
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if len(lines) != 7 {
		t.Fatalf("%d lines for 7 calls:\n%s", len(lines), log)
	}
	for i, want := range []map[string]any{
		{"user": "ada", "cluster": "demo", "hostedVerb": "list", "path": "/api/v1/pods", "decision": "allowed", "as": "admin", "status": 200.0},
		{"user": "vera", "cluster": "demo", "hostedVerb": "list", "path": "/api/v1/secrets", "decision": "denied", "status": 403.0},
		{"user": "eve", "cluster": "demo", "verb": "delete", "path": "/api/v1/nodes/n", "decision": "denied", "status": 403.0},
		{"user": "ada", "path": "/api/v1/namespaces/a/pods/p/proxy", "decision": "allowed", "streaming": true},
		{"user": "ada", "hostedVerb": "create", "path": "/api/v1/namespaces/a/configmaps", "decision": "allowed"},
		{"user": "ada", "resource": "hostedclusters/kubeconfig", "role": "admin", "decision": "allowed", "status": 201.0},
		{"user": "ada", "resource": "hostedclusters/jointoken", "decision": "allowed", "status": 201.0},
	} {
		var got map[string]any
		if err := json.Unmarshal([]byte(lines[i]), &got); err != nil {
			t.Fatal(err)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("line %d: %s is %v, want %v", i, k, got[k], v)
			}
		}
		if got["auditID"] == nil {
			t.Errorf("line %d has no audit ID", i)
		}
	}
	secretHalf := strings.SplitN(fields[4], ".", 2)
	for _, secret := range []string{"query-secret", "header-secret", "path-secret", "body-secret", secretHalf[len(secretHalf)-1], "PRIVATE KEY", "BEGIN"} {
		if strings.Contains(log, secret) {
			t.Error("a secret value is in the audit log")
		}
	}
}

func TestChangedSecretIsUsed(t *testing.T) {
	e := start(t)
	ctx := context.Background()
	path := demoProxy + "/api/v1/pods"
	if got := e.as(t, "vera", "GET", path, ""); got.status != 200 {
		t.Fatalf("%d %s", got.status, got.body)
	}
	secret := &corev1.Secret{}
	key := types.NamespacedName{Namespace: "cloister-demo", Name: "demo-cp-admin-kubeconfig"}
	if err := e.reader.Get(ctx, key, secret); err != nil {
		t.Fatal(err)
	}
	good := secret.Data["super-admin.svc"]
	secret.Data["super-admin.svc"] = []byte(strings.ReplaceAll(string(good), "demo-cp.cloister-demo.svc", "elsewhere.example"))
	if err := e.reader.Update(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if got := e.as(t, "vera", "GET", path, ""); got.status != 200 {
		t.Errorf("within the recheck time: %d", got.status)
	}
	e.clock.step(11 * time.Second)
	if got := e.as(t, "vera", "GET", path, ""); got.status != 503 {
		t.Errorf("a kubeconfig for another server was followed: %d", got.status)
	}
	secret.Data["super-admin.svc"] = good
	if err := e.reader.Update(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if got := e.as(t, "vera", "GET", path, ""); got.status != 200 {
		t.Errorf("after the repair: %d %s", got.status, got.body)
	}

	if err := e.reader.Delete(ctx, &cloisterv1.HostedCluster{ObjectMeta: metav1.ObjectMeta{Name: "demo"}}); err != nil {
		t.Fatal(err)
	}
	e.clock.step(11 * time.Second)
	if got := e.as(t, "vera", "GET", path, ""); got.status != 404 {
		t.Errorf("after the deletion: %d", got.status)
	}
}

func TestLoggableURI(t *testing.T) {
	for path, want := range map[string]string{
		demoProxy + "/api/v1/pods":                        demoProxy + "/api/v1/pods",
		demoProxy + "/api/v1/namespaces/a/pods/p/proxy/x": demoProxy + "/api/v1/namespaces/a/pods/p/proxy",
		demoProxy + "/proxy/x":                            demoProxy + "/proxy",
		base + "/hostedclusters/demo/kubeconfig":          base + "/hostedclusters/demo/kubeconfig",
	} {
		if got := loggableURI(path); got != want {
			t.Errorf("%s: got %s, want %s", path, got, want)
		}
	}
}

func TestStreams(t *testing.T) {
	s := streams{max: 2}
	a, ok1 := s.acquire("ann")
	_, ok2 := s.acquire("ann")
	_, ok3 := s.acquire("ann")
	_, other := s.acquire("bob")
	if !ok1 || !ok2 || ok3 || !other {
		t.Fatalf("%v %v %v %v", ok1, ok2, ok3, other)
	}
	a()
	if _, ok := s.acquire("ann"); !ok {
		t.Error("a place that was given back is not free")
	}
}
