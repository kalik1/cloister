package hosted

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func newRequest(t *testing.T, method, pathAndQuery string, header ...string) (*http.Request, string) {
	t.Helper()
	path, query, _ := strings.Cut(pathAndQuery, "?")
	r := &http.Request{Method: method, URL: &url.URL{Path: "/ignored", RawQuery: query}, Header: http.Header{}}
	for i := 0; i < len(header); i += 2 {
		r.Header.Add(header[i], header[i+1])
	}
	return r, path
}

func TestParseTargetRefusesAmbiguousPaths(t *testing.T) {
	for _, path := range []string{
		"/api/v1/../../other", "/..", "/.", "/api/./v1", "//api/v1/secrets", "/api//v1/secrets", "/api/v1//", "api/v1",
		"/api/v1/pods\\..\\secrets", "/api/v1/pods\n", "/api/v1/pods\x00", "/../../../hostedclusters/other/proxy/api",
	} {
		r, p := newRequest(t, "GET", path)
		if target, err := ParseTarget(r, p); err == nil {
			t.Errorf("%q passed, as %q", path, target.Path)
		}
	}
	for path, want := range map[string]string{
		"": "/", "/": "/", "/apis/": "/apis/", "/api/v1/pods": "/api/v1/pods",
		"/apis/rbac.authorization.k8s.io/v1/clusterroles/system:node": "/apis/rbac.authorization.k8s.io/v1/clusterroles/system:node",
		"/api/v1/namespaces/a/pods/..b":                               "/api/v1/namespaces/a/pods/..b",
	} {
		r, p := newRequest(t, "GET", path)
		target, err := ParseTarget(r, p)
		if err != nil || target.Path != want {
			t.Errorf("%q: got %v, %v; want %q", path, target, err, want)
		}
	}
}

func TestParseTargetUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header []string
		want   string
		fails  bool
	}{
		{name: "plain call"},
		{name: "Upgrade without Connection is no upgrade", header: []string{"Upgrade", "websocket"}},
		{name: "websocket", header: []string{"Connection", "keep-alive, Upgrade", "Upgrade", "websocket"}, want: "websocket"},
		{name: "SPDY", header: []string{"Connection", "Upgrade", "Upgrade", "SPDY/3.1"}, want: "spdy/3.1"},
		{name: "h2c", header: []string{"Connection", "Upgrade", "Upgrade", "h2c"}, fails: true},
		{name: "two protocols", header: []string{"Connection", "Upgrade", "Upgrade", "websocket", "Upgrade", "h2c"}, fails: true},
		{name: "a list", header: []string{"Connection", "Upgrade", "Upgrade", "websocket, h2c"}, fails: true},
		{name: "no protocol", header: []string{"Connection", "Upgrade"}, fails: true},
	} {
		r, p := newRequest(t, "GET", "/api/v1/pods", tc.header...)
		target, err := ParseTarget(r, p)
		if (err != nil) != tc.fails || (err == nil && target.Upgrade != tc.want) {
			t.Errorf("%s: got %+v, %v", tc.name, target, err)
		}
	}
}

func TestViewer(t *testing.T) {
	ws := []string{"Connection", "Upgrade", "Upgrade", "websocket"}
	const pod = "/api/v1/namespaces/a/pods/p"
	for _, tc := range []struct {
		method, path string
		header       []string
		allowed      bool
	}{
		{"GET", "/version", nil, true},
		{"GET", "/openapi/v3", nil, true},
		{"GET", "/api/v1/pods", nil, true},
		{"HEAD", "/api/v1/pods", nil, true},
		{"GET", "/api/v1/nodes", nil, true},
		{"GET", "/api/v1/nodes/n/status", nil, true},
		{"GET", "/api/v1/pods?watch=1", ws, true},
		{"GET", pod + "/log?follow=1", nil, true},
		{"GET", pod + "/log?follow=1", ws, true},
		{"GET", "/apis/example.com/v1/secrets", nil, true},

		{"GET", "/api/v1/secrets", nil, false},
		{"HEAD", "/api/v1/secrets", nil, false},
		{"GET", "/api/v1/secrets/", nil, false},
		{"GET", "/api/v1/secrets?watch=1", nil, false},
		{"GET", "/api/v1/secrets?watch=1", ws, false},
		{"GET", "/api/v1/watch/secrets", nil, false},
		{"GET", "/api/v1/watch/namespaces/a/secrets/s", nil, false},
		{"GET", "/api/v1/namespaces/a/secrets", nil, false},
		{"GET", "/api/v1/namespaces/a/secrets/s", nil, false},
		{"GET", pod + "/exec?command=sh", ws, false},
		{"GET", pod + "/exec?command=sh", nil, false},
		{"GET", pod + "/exec?command=sh&watch=1", ws, false},
		{"GET", pod + "/attach", ws, false},
		{"GET", pod + "/portforward?ports=80", ws, false},
		{"GET", pod + "/proxy", nil, false},
		{"GET", pod + "/proxy/metrics", nil, false},
		{"GET", "/api/v1/namespaces/a/services/s/proxy/", nil, false},
		{"GET", "/api/v1/nodes/n/proxy/pods", nil, false},
		{"GET", "/api/v1/nodes/n/log", nil, false},
		{"GET", "/api/v1/nodes/n/configz", nil, false},
		{"GET", "/api/v1/proxy/nodes/n/pods", nil, false},
		{"GET", "/version", ws, false},
		{"GET", "/api/v1/pods", ws, false},
		{"POST", "/api/v1/namespaces/a/pods", nil, false},
		// Questions about self are a POST that stores nothing; with a switch of protocol they are no such question.
		{"POST", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", nil, true},
		{"POST", "/apis/authorization.k8s.io/v1/selfsubjectrulesreviews", nil, true},
		{"POST", "/apis/authentication.k8s.io/v1/selfsubjectreviews", nil, true},
		{"POST", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", ws, false},
		{"POST", "/apis/authorization.k8s.io/v1/subjectaccessreviews", nil, false},
		{"POST", "/apis/authentication.k8s.io/v1/tokenreviews", nil, false},
		{"PUT", "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", nil, false},
		{"DELETE", pod, nil, false},
		{"PATCH", pod, nil, false},
		{"PUT", pod, nil, false},
	} {
		r, p := newRequest(t, tc.method, tc.path, tc.header...)
		target, err := ParseTarget(r, p)
		if err != nil {
			t.Errorf("%s %s: %v", tc.method, tc.path, err)
			continue
		}
		if err := target.checkViewer(tc.method); (err == nil) != tc.allowed {
			t.Errorf("%s %s (upgrade %q): got %v, want allowed=%v", tc.method, tc.path, target.Upgrade, err, tc.allowed)
		}
	}
}

func TestLongRunningAndAuditPath(t *testing.T) {
	for _, tc := range []struct {
		path, audit string
		long        bool
	}{
		{"/api/v1/pods", "/api/v1/pods", false},
		{"/api/v1/pods?watch=true", "/api/v1/pods", true},
		{"/api/v1/pods?watch=false", "/api/v1/pods", false},
		{"/api/v1/namespaces/a/pods/p/log", "/api/v1/namespaces/a/pods/p/log", true},
		{"/api/v1/namespaces/a/pods/p/proxy/login/s3cret", "/api/v1/namespaces/a/pods/p/proxy", true},
		{"/api/v1/namespaces/proxy/pods/p/proxy/s3cret", "/api/v1/namespaces/proxy", true},
		{"/api/v1/proxy/nodes/n/s3cret", "/api/v1/proxy", true},
		{"/version", "/version", false},
	} {
		r, p := newRequest(t, "GET", tc.path)
		target, err := ParseTarget(r, p)
		if err != nil {
			t.Fatal(err)
		}
		if target.LongRunning() != tc.long || target.AuditPath() != tc.audit {
			t.Errorf("%s: long running %v, audit path %q", tc.path, target.LongRunning(), target.AuditPath())
		}
	}
}
