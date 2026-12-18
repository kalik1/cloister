package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// hostedAPI stands in for the API server of a hosted cluster whose people fill it as they like. It answers lists
// the way Kubernetes does: at most "limit" objects, and a token for the rest.
type hostedAPI struct {
	*httptest.Server
	// lists are the objects of each kind, by the path of the list.
	lists    map[string][]any
	requests atomic.Int32
	// largest is the size of the largest answer.
	largest atomic.Int64
}

const (
	nodesPath    = "/api/v1/nodes"
	servicesPath = "/api/v1/services"
	csrPath      = "/apis/certificates.k8s.io/v1/certificatesigningrequests"
)

// listKinds are what the lists call themselves, by path.
var listKinds = map[string][2]string{
	nodesPath: {"v1", "NodeList"}, servicesPath: {"v1", "ServiceList"}, csrPath: {"certificates.k8s.io/v1", "CertificateSigningRequestList"},
}

func newHostedAPI(t *testing.T, lists map[string][]any) *hostedAPI {
	t.Helper()
	h := &hostedAPI{lists: lists}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		items, known := h.lists[r.URL.Path]
		if !known || r.Method != http.MethodGet {
			http.Error(w, "the test does not expect "+r.Method+" "+r.URL.Path, http.StatusNotFound)
			return
		}
		h.requests.Add(1)
		from, _ := strconv.Atoi(r.URL.Query().Get("continue"))
		to := len(items)
		token := ""
		if limit, _ := strconv.Atoi(r.URL.Query().Get("limit")); limit > 0 && from+limit < to {
			to = from + limit
			token = strconv.Itoa(to)
		}
		raw, err := json.Marshal(map[string]any{"apiVersion": listKinds[r.URL.Path][0], "kind": listKinds[r.URL.Path][1], "metadata": map[string]any{"continue": token}, "items": items[from:to]})
		if err != nil {
			t.Error(err)
		}
		if n := int64(len(raw)); n > h.largest.Load() {
			h.largest.Store(n)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(h.Close)
	return h
}

// client is the controller's client of this hosted cluster, with a limit on each answer.
func (h *hostedAPI) client(t *testing.T, maxAnswer int64) client.Client {
	t.Helper()
	// Without the client's own brake: the test counts requests, and does not wait for them.
	cfg := &rest.Config{Host: h.URL, Timeout: hostedTimeout, QPS: -1}
	cfg.Wrap(limitAnswers(maxAnswer))
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(corev1.SchemeGroupVersion.WithKind("Node"), meta.RESTScopeRoot)
	mapper.Add(corev1.SchemeGroupVersion.WithKind("Service"), meta.RESTScopeNamespace)
	mapper.Add(schema.GroupVersionKind{Group: "certificates.k8s.io", Version: "v1", Kind: "CertificateSigningRequest"}, meta.RESTScopeRoot)
	c, err := client.New(cfg, client.Options{Scheme: clientgoscheme.Scheme, Mapper: mapper})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func hostedNodes(n int, annotation string) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = &corev1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("node-%d", i), Annotations: map[string]string{"filled": annotation}},
			Status: corev1.NodeStatus{
				Allocatable: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourcePods: resource.MustParse("110")},
				Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			},
		}
	}
	return out
}

func TestAnswerLimit(t *testing.T) {
	const limit = 1 << 20
	for _, tc := range []struct {
		name string
		// bytes of one node's annotation; five nodes are listed.
		filled  int
		refused bool
	}{
		{"a normal answer", 2000, false},
		{"an answer over the limit", limit / 4, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHostedAPI(t, map[string][]any{nodesPath: hostedNodes(5, strings.Repeat("a", tc.filled))})
			l := &corev1.NodeList{}
			err := h.client(t, limit).List(t.Context(), l)
			if tc.refused != overHostedLimit(err) || (!tc.refused && (err != nil || len(l.Items) != 5)) {
				t.Fatalf("got %d nodes and: %v", len(l.Items), err)
			}
			if tc.refused && (!strings.Contains(err.Error(), "more than 1 MiB") || !strings.Contains(err.Error(), nodesPath)) {
				t.Errorf("the error does not say what was too large: %v", err)
			}
			if tc.refused && h.requests.Load() != 1 {
				t.Errorf("the request was sent %d times: trying again cannot help", h.requests.Load())
			}
		})
	}
}

func TestLimitedBody(t *testing.T) {
	for _, tc := range []struct {
		size, limit int
		refused     bool
	}{{0, 10, false}, {9, 10, false}, {10, 10, false}, {11, 10, true}, {5000, 10, true}} {
		b := &limitedBody{ReadCloser: io.NopCloser(strings.NewReader(strings.Repeat("a", tc.size))), left: int64(tc.limit), max: int64(tc.limit)}
		got, err := io.ReadAll(b)
		if tc.refused != overHostedLimit(err) || (!tc.refused && len(got) != tc.size) || len(got) > tc.limit {
			t.Errorf("%d bytes with a limit of %d: read %d, %v", tc.size, tc.limit, len(got), err)
		}
	}
}

func TestEachPage(t *testing.T) {
	for _, tc := range []struct {
		name            string
		nodes           int
		pages, requests int
		refused         bool
	}{
		{"no nodes", 0, 1, 1, false},
		{"one page", hostedPage, 1, 1, false},
		{"three pages", 2*hostedPage + 20, 3, 3, false},
		{"as many as are read", maxHostedObjects, maxHostedObjects / hostedPage, maxHostedObjects / hostedPage, false},
		{"more than are read", maxHostedObjects + 1, maxHostedObjects / hostedPage, maxHostedObjects/hostedPage + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHostedAPI(t, map[string][]any{nodesPath: hostedNodes(tc.nodes, "")})
			template := &corev1.NodeList{}
			pages, seen, largest := 0, map[string]bool{}, 0
			err := eachPage(t.Context(), h.client(t, maxHostedAnswer), template, func(page *corev1.NodeList) error {
				pages++
				largest = max(largest, len(page.Items))
				for _, n := range page.Items {
					seen[n.Name] = true
				}
				return nil
			})
			if tc.refused != overHostedLimit(err) || (!tc.refused && err != nil) {
				t.Fatalf("got: %v", err)
			}
			if pages != tc.pages || int(h.requests.Load()) != tc.requests || largest > hostedPage || len(template.Items) != 0 {
				t.Errorf("%d pages in %d requests, the largest of %d", pages, h.requests.Load(), largest)
			}
			if !tc.refused && len(seen) != tc.nodes {
				t.Errorf("%d of %d nodes were seen", len(seen), tc.nodes)
			}
		})
	}
	t.Run("the visitor stops it", func(t *testing.T) {
		h := newHostedAPI(t, map[string][]any{nodesPath: hostedNodes(3*hostedPage, "")})
		stop := errors.New("enough")
		err := eachPage(t.Context(), h.client(t, maxHostedAnswer), &corev1.NodeList{}, func(*corev1.NodeList) error { return stop })
		if !errors.Is(err, stop) || h.requests.Load() != 1 {
			t.Errorf("%v after %d requests", err, h.requests.Load())
		}
	})
}

// The case of the security review: a tenant fills its cluster with objects of 250 KB each; 2000 of them, read in
// one piece, are 500 MB in a controller with a limit of 512 MiB. Here are two pages of each kind, to keep the test
// short: more of them are only more pages of the same size.
func TestAFullHostedClusterIsReadInPages(t *testing.T) {
	const count, weight = hostedPage + 10, 250_000
	filler := strings.Repeat("a", weight)
	services := make([]any, count)
	for i := range services {
		services[i] = &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: fmt.Sprintf("s%d", i), UID: "uid", Annotations: map[string]string{"filled": filler}},
			Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, Ports: []corev1.ServicePort{{Port: 80, NodePort: 30080}}},
		}
	}
	h := newHostedAPI(t, map[string][]any{servicesPath: services, nodesPath: hostedNodes(count, filler), csrPath: nil})
	c := h.client(t, maxHostedAnswer)

	got, err := loadBalancerServices(t.Context(), c)
	if err != nil || len(got) != count {
		t.Fatalf("%d Services, %v", len(got), err)
	}
	kept := 0
	for _, s := range got {
		kept += s.Size()
	}
	if kept > count*200 || got[7].Name != "s7" || got[7].Spec.Ports[0].NodePort != 30080 || len(got[7].Annotations) != 0 {
		t.Errorf("%d bytes are kept of %d Services; one of them is %+v", kept, count, got[7].ObjectMeta)
	}

	var total corev1.ResourceList
	var ready int32
	err = eachPage(t.Context(), c, &corev1.NodeList{}, func(page *corev1.NodeList) error {
		total, ready = addCapacity(total, page.Items), ready+readyNodes(page.Items)
		return nil
	})
	cpu, pods := total[corev1.ResourceCPU], total[corev1.ResourcePods]
	if err != nil || ready != count || cpu.Value() != 2*count || pods.Value() != 110*count {
		t.Errorf("%d nodes ready with %s processors and %s pods, %v", ready, cpu.String(), pods.String(), err)
	}
	if largest := h.largest.Load(); largest > maxHostedAnswer || largest < weight {
		t.Errorf("the largest answer had %d bytes", largest)
	}
}

func TestTooMuchToKeep(t *testing.T) {
	// Sources are a part of a Service that publishing needs, and their owner can make the list as long as he likes.
	sources := make([]string, 60000)
	for i := range sources {
		sources[i] = fmt.Sprintf("10.%d.%d.0/24", i/256, i%256)
	}
	services := make([]any, 12)
	for i := range services {
		services[i] = &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: fmt.Sprintf("s%d", i)},
			Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, LoadBalancerSourceRanges: sources},
		}
	}
	h := newHostedAPI(t, map[string][]any{servicesPath: services})
	_, err := loadBalancerServices(t.Context(), h.client(t, maxHostedAnswer))
	if !overHostedLimit(err) || !strings.Contains(err.Error(), "LoadBalancer Services") {
		t.Errorf("got: %v", err)
	}
}

func TestCertificateRequestsAreReadInPages(t *testing.T) {
	requests := make([]any, 3*hostedPage)
	for i := range requests {
		// Of another signer: none is for the controller to answer.
		requests[i] = &certificatesv1.CertificateSigningRequest{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("csr-%d", i)},
			Spec: certificatesv1.CertificateSigningRequestSpec{SignerName: certificatesv1.KubeAPIServerClientSignerName}}
	}
	h := newHostedAPI(t, map[string][]any{csrPath: requests})
	r := &clusterRun{ClusterReconciler: &ClusterReconciler{Client: testClient(t)}, hc: testCluster()}
	if err := r.approveKubeletCertificates(t.Context(), h.client(t, maxHostedAnswer)); err != nil || h.requests.Load() != 3 {
		t.Errorf("%v after %d requests", err, h.requests.Load())
	}
}

func TestPausesAfterASlowCluster(t *testing.T) {
	var h hostedClients
	now := time.Now()
	if h.resting("demo", now) {
		t.Fatal("a cluster that never failed rests")
	}
	want := []time.Duration{firstRest, 2 * firstRest, 4 * firstRest, 8 * firstRest, maxRest, maxRest}
	for i, length := range want {
		h.tired("demo", now)
		if !h.resting("demo", now.Add(length-time.Second)) || h.resting("demo", now.Add(length)) {
			t.Errorf("failure %d: the pause is not %s", i+1, length)
		}
		now = now.Add(length)
	}
	if h.resting("other", now.Add(-time.Second)) {
		t.Error("another cluster rests too")
	}
	h.tired("demo", now)
	h.fine("demo")
	h.tired("demo", now)
	if h.resting("demo", now.Add(firstRest)) {
		t.Error("a cluster that answered again starts with a long pause")
	}
	h.forget("demo")
	if h.resting("demo", now) {
		t.Error("a cluster that is gone still rests")
	}
}

// A cluster in a pause costs nothing: the hosted API server is not asked, and the round is no failure.
func TestWorkInsideLeavesARestingClusterAlone(t *testing.T) {
	r := &clusterRun{ClusterReconciler: &ClusterReconciler{Client: testClient(t)}, hc: testCluster()}
	r.clients.tired(r.hc.Name, time.Now())
	if err := r.workInside(t.Context()); err != nil || !r.waiting {
		t.Errorf("waiting %v, %v", r.waiting, err)
	}
}

func TestWorkInsideReportsWhatIsTooLarge(t *testing.T) {
	limit := &hostedLimitError{"the hosted API server answered GET /api/v1/nodes with more than 32 MiB"}
	for _, tc := range []struct {
		err             error
		reason, message string
	}{
		{context.DeadlineExceeded, "Unreachable", "The hosted API server does not answer: context deadline exceeded"},
		{fmt.Errorf("read: %w", limit), reasonTooLarge, "The nodes of the cluster cannot be read: read: " + limit.text},
	} {
		u := &unreachableError{tc.err}
		if u.reason() != tc.reason || u.Error() != tc.message {
			t.Errorf("%q: %q", u.reason(), u.Error())
		}
	}
}
