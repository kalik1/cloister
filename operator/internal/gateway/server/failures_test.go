package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

// raw sends bytes to the gateway as the API server's aggregator, and reads the answer. Go's own client refuses to
// send what these tests send.
func (e *env) raw(t *testing.T, request string) (int, string) {
	t.Helper()
	conn, err := tls.Dial("tcp", e.address, &tls.Config{RootCAs: e.roots, ServerName: serviceName, Certificates: []tls.Certificate{e.frontProxy(t)}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("no answer: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// A connection to a hosted cluster serves everybody who uses that cluster. Making a new one costs reads of the
// management cluster and writes in the hosted cluster. So a call that fails for a reason of its own must leave it.
func TestACallThatFailsOnItsOwnKeepsTheConnection(t *testing.T) {
	e := start(t)
	pods := demoProxy + "/api/v1/namespaces/a/pods"
	if got := e.as(t, "ada", "GET", pods, ""); got.status != 200 || e.hosted.connections() == 0 {
		t.Fatalf("the first call: %d %s", got.status, got.body)
	}
	made := e.hosted.connections()

	for _, tc := range []struct {
		name string
		call func() (int, string)
		want int
		text string
	}{
		{"the caller sends a body that breaks off", func() (int, string) {
			return e.raw(t, fmt.Sprintf("POST %s HTTP/1.1\r\nHost: %s\r\nX-Remote-User: ada\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n8\r\n{\"kind\":\r\nnot a length\r\n", pods, serviceName))
		}, 400, "the body of the request could not be read to its end"},
		{"a kubelet refuses the hosted API server", func() (int, string) {
			got := e.as(t, "ada", "GET", pods+"/p/log", "")
			return got.status, got.body
		}, 503, "not signed in (401)"},
		{"an API in the hosted cluster refuses", func() (int, string) {
			got := e.as(t, "ada", "GET", demoProxy+"/unauthorized", "")
			return got.status, got.body
		}, 503, "not signed in (401)"},
		{"a redirect to another server", func() (int, string) {
			got := e.as(t, "ada", "GET", demoProxy+"/redirect/away", "")
			return got.status, got.body
		}, 503, "redirect to another server"},
	} {
		// More than once, and with time between: no number of such calls may do it either.
		for range 3 {
			status, body := tc.call()
			if status != tc.want || !strings.Contains(body, tc.text) {
				t.Errorf("%s: got %d %s", tc.name, status, body)
			}
			e.clock.step(2 * time.Second)
			if got := e.as(t, "vera", "GET", pods, ""); got.status != 200 {
				t.Errorf("%s: the next call of another user got %d %s", tc.name, got.status, got.body)
			}
		}
		if n := e.hosted.connections(); n != made {
			t.Errorf("%s: the gateway made a new connection (RBAC applied %d times, before %d)", tc.name, n, made)
		}
	}
}

// A 401 can also mean what it says: the hosted cluster has new keys. Then the gateway must not wait for its usual
// time to read the Secret again.
func TestA401MakesTheGatewayReadTheKeysAgain(t *testing.T) {
	e := start(t)
	ctx := context.Background()
	pods := demoProxy + "/api/v1/namespaces/a/pods"
	if got := e.as(t, "ada", "GET", pods, ""); got.status != 200 {
		t.Fatalf("the first call: %d %s", got.status, got.body)
	}
	made := e.hosted.connections()

	// Kamaji writes the Secret again: the same keys here, which is enough to see who reads it.
	secret := &corev1.Secret{}
	if err := e.reader.Get(ctx, types.NamespacedName{Namespace: "cloister-demo", Name: "demo-cp-admin-kubeconfig"}, secret); err != nil {
		t.Fatal(err)
	}
	secret.Annotations = map[string]string{"written": "again"}
	if err := e.reader.Update(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if got := e.as(t, "ada", "GET", pods, ""); got.status != 200 || e.hosted.connections() != made {
		t.Fatalf("within the recheck time the Secret was read again: %d", got.status)
	}

	if got := e.as(t, "ada", "GET", demoProxy+"/unauthorized", ""); got.status != 503 {
		t.Fatalf("unauthorized: %d", got.status)
	}
	// Not at once: who can make a hosted cluster answer 401 must not make the gateway read with every call.
	if got := e.as(t, "ada", "GET", pods, ""); got.status != 200 || e.hosted.connections() != made {
		t.Errorf("the Secret was read again at once: %d", got.status)
	}
	e.clock.step(2 * time.Second)
	if got := e.as(t, "ada", "GET", pods, ""); got.status != 200 || e.hosted.connections() == made {
		t.Errorf("two seconds after a 401 the new Secret is not in use: %d %s", got.status, got.body)
	}
}

// A hosted API server that is gone is another matter: the connection is dropped, and the answer says where to look.
func TestAServerThatDoesNotAnswerLosesTheConnection(t *testing.T) {
	e := start(t)
	pods := demoProxy + "/api/v1/namespaces/a/pods"
	if got := e.as(t, "ada", "GET", pods, ""); got.status != 200 {
		t.Fatalf("the first call: %d %s", got.status, got.body)
	}
	made := e.hosted.connections()
	e.hosted.fail(true)
	if got := e.as(t, "ada", "GET", pods, ""); got.status != 503 || !strings.Contains(got.body, "does not answer: check that its control plane runs") {
		t.Errorf("a server that is gone: %d %s", got.status, got.body)
	}
	e.hosted.fail(false)
	if got := e.as(t, "ada", "GET", pods, ""); got.status != 200 || e.hosted.connections() == made {
		t.Errorf("after it came back: %d, RBAC applied %d times, before %d", got.status, e.hosted.connections(), made)
	}
}

// Both of Go's HTTP servers refuse such a header before the gateway sees the call, so no user name can break the
// header that carries it to the hosted cluster.
func TestAUserNameWithAControlCharacterDoesNotArrive(t *testing.T) {
	e := start(t)
	status, _ := e.raw(t, fmt.Sprintf("GET %s/api/v1/pods HTTP/1.1\r\nHost: %s\r\nX-Remote-User: ada\x01\r\n\r\n", demoProxy, serviceName))
	if status != http.StatusBadRequest || e.hosted.count() != 0 {
		t.Errorf("got %d, %d calls arrived", status, e.hosted.count())
	}
}
