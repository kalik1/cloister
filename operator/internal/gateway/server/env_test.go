package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/server/dynamiccertificates"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/gorilla/websocket"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
	"github.com/kalik1/cloister/operator/internal/gateway/certs"
	"github.com/kalik1/cloister/operator/internal/gateway/hosted"
)

const (
	serviceName = "cloister-gateway.cloister-system.svc"
	base        = "/apis/gateway.cloister.magesgate.com/v1alpha1"
	demoProxy   = base + "/hostedclusters/demo/proxy"
)

// --- certificates -----------------------------------------------------------

type testCA struct {
	cert        *x509.Certificate
	key         *ecdsa.PrivateKey
	pem, keyPEM []byte
}

func newCA(t *testing.T, name string) *testCA {
	t.Helper()
	ca := &testCA{}
	ca.pem, ca.keyPEM, ca.cert, ca.key = ca.sign(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	})
	return ca
}

// sign makes a certificate, self-signed when the CA has none yet.
func (ca *testCA) sign(t *testing.T, tmpl *x509.Certificate) (certPEM, keyPEM []byte, cert *x509.Certificate, key *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = big.NewInt(time.Now().UnixNano())
	tmpl.NotBefore, tmpl.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour)
	parent, signer := tmpl, key
	if ca.cert != nil {
		parent, signer = ca.cert, ca.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, key.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ = x509.ParseCertificate(der)
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), cert, key
}

func (ca *testCA) client(t *testing.T, cn string, groups ...string) tls.Certificate {
	t.Helper()
	certPEM, keyPEM, _, _ := ca.sign(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: cn, Organization: groups}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return pair
}

// --- the management cluster --------------------------------------------------

type staticFrontProxy struct {
	dynamiccertificates.CAContentProvider
}

func (*staticFrontProxy) UsernameHeaders() []string     { return []string{"X-Remote-User"} }
func (*staticFrontProxy) UIDHeaders() []string          { return []string{"X-Remote-Uid"} }
func (*staticFrontProxy) GroupHeaders() []string        { return []string{"X-Remote-Group"} }
func (*staticFrontProxy) ExtraHeaderPrefixes() []string { return []string{"X-Remote-Extra-"} }
func (*staticFrontProxy) AllowedClientNames() []string  { return []string{"front-proxy-client"} }

// allowed is the RBAC of these tests, as "user verb resource/subresource name".
var allowed = []string{
	"vera get hostedclusters/proxy demo", // cloister-viewer: reads, issues nothing
	"olga get hostedclusters/proxy demo", // a viewer of spec.access: read-only kubeconfigs too
	"olga create hostedclusters/kubeconfig demo",
	"olga create hostedclusters/viewerkubeconfig demo",
	"carl create hostedclusters/proxy demo", // a role somebody wrote without update
	"carl get hostedclusters/proxy demo",
}

func authorize(s authorizationv1.SubjectAccessReviewSpec) bool {
	if a := s.NonResourceAttributes; a != nil {
		return strings.HasPrefix(a.Path, "/apis") && slices.Contains(s.Groups, "system:authenticated")
	}
	a := s.ResourceAttributes
	if a == nil || a.Group != api.GroupName || a.Namespace != "" {
		return false
	}
	switch s.User {
	case "ada": // administrator of demo, gone and down
		return a.Name == "demo" || a.Name == "gone" || a.Name == "down" || (a.Resource == "bootmedia" && a.Verb == "create")
	}
	return slices.Contains(allowed, strings.Join([]string{s.User, a.Verb, a.Resource + "/" + a.Subresource, a.Name}, " "))
}

func managementAPI(t *testing.T) kubernetes.Interface {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var review authorizationv1.SubjectAccessReview
		if r.URL.Path != "/apis/authorization.k8s.io/v1/subjectaccessreviews" || json.NewDecoder(r.Body).Decode(&review) != nil {
			http.Error(w, "unexpected call", http.StatusBadRequest)
			return
		}
		review.APIVersion, review.Kind = "authorization.k8s.io/v1", "SubjectAccessReview"
		review.Status.Allowed = authorize(review.Spec)
		writeObject(w, http.StatusCreated, &review)
	}))
	t.Cleanup(srv.Close)
	cs, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL, ContentConfig: rest.ContentConfig{ContentType: "application/json"}})
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// --- the hosted cluster ------------------------------------------------------

// seen is a call as the hosted API server got it.
type seen struct {
	Method, Path, Query, Proto, Body string
	Header                           http.Header
}

// hostedAPI is a hosted API server that answers with what it got. It accepts client certificates of its own CA only,
// as the real one does.
type hostedAPI struct {
	*httptest.Server
	ca *testCA

	mu    sync.Mutex
	calls []seen
	// broken: nothing connects, as when no control plane pod runs.
	broken bool
	// grants counts the RBAC that the gateway applied: it does so once for each connection it makes.
	grants int
	// events are sent to a watch, one by one.
	events chan string
}

func newHostedAPI(t *testing.T) *hostedAPI {
	t.Helper()
	h := &hostedAPI{ca: newCA(t, "kubernetes"), events: make(chan string)}
	certPEM, keyPEM, _, _ := h.ca.sign(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "kube-apiserver"}, DNSNames: []string{"demo-cp.cloister-demo.svc"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(h.ca.cert)
	h.Server = httptest.NewUnstartedServer(h)
	h.EnableHTTP2 = true
	h.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: tls.VersionTLS12}
	h.StartTLS()
	t.Cleanup(func() { h.CloseClientConnections(); h.Close() })
	return h
}

func (h *hostedAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body []byte
	if r.Header.Get("Upgrade") == "" {
		body, _ = io.ReadAll(r.Body)
	}
	call := seen{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Proto: r.Proto, Body: string(body), Header: r.Header.Clone()}
	h.mu.Lock()
	if strings.HasPrefix(r.URL.Path, "/apis/rbac.authorization.k8s.io/") {
		h.grants++
	} else {
		h.calls = append(h.calls, call)
	}
	h.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/exec") && strings.EqualFold(r.Header.Get("Upgrade"), "websocket"):
		h.echoWebSocket(w, r)
	case strings.HasSuffix(r.URL.Path, "/exec"):
		h.echoRaw(w)
	case r.URL.Query().Get("watch") == "true":
		w.Header().Set("Content-Type", "application/json")
		w.(http.Flusher).Flush()
		for {
			select {
			case e := <-h.events:
				_, _ = io.WriteString(w, e+"\n")
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	case r.URL.Path == "/unauthorized", strings.HasSuffix(r.URL.Path, "/log"):
		// As the API server answers for itself, and for a kubelet that refused it.
		writeObject(w, http.StatusUnauthorized, &metav1.Status{Status: metav1.StatusFailure, Code: http.StatusUnauthorized, Reason: metav1.StatusReasonUnauthorized, Message: "Unauthorized"})
	case strings.HasSuffix(r.URL.Path, "/proxy/shop/cart"):
		// The API server leaves such a Location of an application as it is.
		w.Header().Set("Location", "../login?next=cart")
		w.WriteHeader(http.StatusFound)
	case strings.HasSuffix(r.URL.Path, "/proxy/out"):
		w.Header().Set("Location", "../../../../../../../../../../../../version")
		w.WriteHeader(http.StatusFound)
	case r.URL.Path == "/redirect/here":
		w.Header().Set("Location", "/api/v1/nodes?limit=1")
		w.WriteHeader(http.StatusMovedPermanently)
	case r.URL.Path == "/redirect/away":
		w.Header().Set("Location", "https://evil.example/")
		w.WriteHeader(http.StatusFound)
	case strings.Contains(r.URL.Path, "/proxy/"):
		w.Header().Set("Set-Cookie", "session=1")
		w.Header().Set("Www-Authenticate", "Basic")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "<script>")
	default:
		var obj any = call
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/secrets") {
			obj = json.RawMessage(body)
		}
		writeObject(w, http.StatusOK, obj)
	}
}

func (h *hostedAPI) echoWebSocket(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{Subprotocols: []string{"v5.channel.k8s.io"}, CheckOrigin: func(*http.Request) bool { return true }}
	// As an application behind the pod proxy could answer.
	conn, err := up.Upgrade(w, r, http.Header{"Set-Cookie": {"session=1"}, "Access-Control-Allow-Origin": {"*"}})
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	for {
		kind, msg, err := conn.ReadMessage()
		if err != nil || conn.WriteMessage(kind, msg) != nil {
			return
		}
	}
}

// echoRaw switches to SPDY as the API server does, and echoes bytes: the gateway does not look into the stream.
func (h *hostedAPI) echoRaw(w http.ResponseWriter) {
	conn, buf, err := w.(http.Hijacker).Hijack()
	if err != nil {
		http.Error(w, "this needs HTTP/1.1", http.StatusInternalServerError)
		return
	}
	defer func() { _ = conn.Close() }()
	_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: SPDY/3.1\r\nX-Stream-Protocol-Version: v4.channel.k8s.io\r\nSet-Cookie: session=1\r\nLocation: https://evil.example/\r\n\r\n")
	_, _ = io.Copy(conn, buf)
}

func (h *hostedAPI) last(t *testing.T) seen {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.calls) == 0 {
		t.Fatal("nothing reached the hosted API server")
	}
	return h.calls[len(h.calls)-1]
}

func (h *hostedAPI) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.calls)
}

// fail makes the hosted API server drop its connections and take no new one, or work again.
func (h *hostedAPI) fail(broken bool) {
	h.mu.Lock()
	h.broken = broken
	h.mu.Unlock()
	h.CloseClientConnections()
}

func (h *hostedAPI) isBroken() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.broken
}

// connections is how many connections the gateway has made so far, counted by the RBAC it applied.
func (h *hostedAPI) connections() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.grants
}

// adminSecret is what Kamaji makes.
func (h *hostedAPI) adminSecret(t *testing.T, cluster string) *corev1.Secret {
	t.Helper()
	certPEM, keyPEM, _, _ := h.ca.sign(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "kubernetes-super-admin", Organization: []string{"system:masters"}}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	config := clientcmdapi.NewConfig()
	config.Clusters["c"] = &clientcmdapi.Cluster{Server: "https://" + cluster + "-cp.cloister-" + cluster + ".svc:6443", CertificateAuthorityData: h.ca.pem}
	config.AuthInfos["u"] = &clientcmdapi.AuthInfo{ClientCertificateData: certPEM, ClientKeyData: keyPEM}
	config.Contexts["x"] = &clientcmdapi.Context{Cluster: "c", AuthInfo: "u"}
	config.CurrentContext = "x"
	raw, err := clientcmd.Write(*config)
	if err != nil {
		t.Fatal(err)
	}
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: cluster + "-cp-admin-kubeconfig", Namespace: "cloister-" + cluster}, Data: map[string][]byte{"super-admin.svc": raw}}
}

// --- the gateway -------------------------------------------------------------

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type env struct {
	url     string
	address string
	fpCA    *testCA
	roots   *x509.CertPool
	hosted  *hostedAPI
	reader  client.Client
	audit   *logBuffer
	clock   *movableClock
}

// movableClock is the real time plus what a test adds.
type movableClock struct {
	clock.RealClock
	mu  sync.Mutex
	add time.Duration
}

func (c *movableClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.add)
}

func (c *movableClock) step(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.add += d
}

func cluster(name string) *cloisterv1.HostedCluster {
	hc := &cloisterv1.HostedCluster{ObjectMeta: metav1.ObjectMeta{Name: name}}
	hc.Spec.KubernetesVersion, hc.Status.Version, hc.Status.Endpoint = "v1.36.7", "v1.36.7", "https://192.0.2.10:31443"
	return hc
}

func start(t *testing.T) *env {
	t.Helper()
	e := &env{fpCA: newCA(t, "front-proxy-ca"), hosted: newHostedAPI(t), audit: &logBuffer{}, clock: &movableClock{}}
	scheme := runtime.NewScheme()
	_, _ = corev1.AddToScheme(scheme), cloisterv1.AddToScheme(scheme)
	e.reader = fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		cluster("demo"), cluster("down"), e.hosted.adminSecret(t, "demo"),
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "demo-cp-ca", Namespace: "cloister-demo"}, Data: map[string][]byte{"ca.crt": e.hosted.ca.pem, "ca.key": e.hosted.ca.keyPEM}},
	).Build()

	bundle, err := certs.Generate(time.Now(), []string{serviceName})
	if err != nil {
		t.Fatal(err)
	}
	serving, err := dynamiccertificates.NewStaticCertKeyContent("serving", bundle.Cert, bundle.Key)
	if err != nil {
		t.Fatal(err)
	}
	fpCA, err := dynamiccertificates.NewStaticCAContent("front-proxy", e.fpCA.pem)
	if err != nil {
		t.Fatal(err)
	}
	authz, err := NewAuthorizer(managementAPI(t).AuthorizationV1())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "demo-cp.cloister-demo.svc:6443" {
			t.Errorf("the gateway connects to %s", address)
		}
		if e.hosted.isBroken() {
			return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("connection refused")}
		}
		return (&net.Dialer{}).DialContext(ctx, network, e.hosted.Listener.Addr().String())
	}
	s, err := New(Config{
		Listener: ln, ServingCert: serving, FrontProxy: &staticFrontProxy{fpCA}, Authorizer: authz,
		Audit: slog.New(slog.NewJSONHandler(e.audit, nil)),
		Dispatcher: &Dispatcher{
			Reader: e.reader, Connector: &hosted.Connector{Reader: e.reader, Clock: e.clock, Dial: dial}, Authorizer: authz,
			Namespace: "cloister-system", Clock: e.clock,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := s.PrepareRun().RunWithContext(ctx); err != nil {
			t.Errorf("server: %v", err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	e.address, e.url, e.roots = ln.Addr().String(), "https://"+ln.Addr().String(), x509.NewCertPool()
	e.roots.AppendCertsFromPEM(bundle.CACert)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		resp, err := e.client().Get(e.url + "/livez")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return e
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not start")
		}
	}
}

func (e *env) tls(certs ...tls.Certificate) *tls.Config {
	return &tls.Config{RootCAs: e.roots, ServerName: serviceName, Certificates: certs, MinVersion: tls.VersionTLS12}
}

func (e *env) client(certs ...tls.Certificate) *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: e.tls(certs...)},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// frontProxy is the API server's aggregator.
func (e *env) frontProxy(t *testing.T) tls.Certificate { return e.fpCA.client(t, "front-proxy-client") }

type answer struct {
	status int
	body   string
	header http.Header
}

// as calls the gateway the way the API server does for a user.
func (e *env) as(t *testing.T, userName, method, path, body string, header ...string) answer {
	t.Helper()
	return e.do(t, e.client(e.frontProxy(t)), method, path, body, append([]string{"X-Remote-User", userName, "X-Remote-Group", "system:authenticated"}, header...)...)
}

func (e *env) do(t *testing.T, c *http.Client, method, path, body string, header ...string) answer {
	t.Helper()
	req, err := http.NewRequest(method, e.url+"/", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	// As it is, unclean parts included.
	p, query, _ := strings.Cut(path, "?")
	req.URL.Path, req.URL.RawQuery = p, query
	for i := 0; i < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return answer{resp.StatusCode, string(out), resp.Header}
}
