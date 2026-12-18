package hosted

import "testing"

func TestLeadBack(t *testing.T) {
	const base = "/apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/demo/proxy"
	const app = "/api/v1/namespaces/shop/services/web/proxy"
	for _, tc := range []struct {
		name, at, location string
		// want is the path under base. Empty: the reference is refused.
		want string
	}{
		{"a path of the hosted API server", "/redirect", "/api/v1/nodes?limit=1", "/api/v1/nodes?limit=1"},
		{"the slash the API server adds", app, app + "/", app + "/"},
		{"a page beside this one", app + "/", "login", app + "/login"},
		{"a page beside this one, with a dot", app + "/", "./login?next=%2Fcart", app + "/login?next=%2Fcart"},
		{"a page beside a page", app + "/shop/cart", "checkout", app + "/shop/checkout"},
		{"only a query", app + "/list", "?page=2", app + "/list?page=2"},
		{"only a fragment", app + "/list", "#top", app + "/list#top"},
		{"one level up", app + "/shop/cart", "../login", app + "/login"},
		{"a space in the path", app + "/", "my page", app + "/my%20page"},
		// Above the root of the hosted API server there is nothing: it stays in this cluster.
		{"up and out", app + "/", "../../../../../../../../../../../../api/v1/namespaces/kube-system/secrets", "/api/v1/namespaces/kube-system/secrets"},
		{"up and out, from the root", "/x", "/../../../../../../apis", "/apis"},
		{"up and out, to another cluster", app + "/", "../../../../../../../../../../hostedclusters/other/proxy/api", "/hostedclusters/other/proxy/api"},

		{"another server", app + "/", "https://evil.example/", ""},
		{"another server, without a scheme", app + "/", "//evil.example/", ""},
		{"another server, as browsers read backslashes", app + "/", `\\evil.example/`, ""},
		{"another server, after a slash", app + "/", `/\evil.example/`, ""},
		{"up, as browsers read backslashes", app + "/", `..\..\..\..\..\..\..\..\..\..\x`, ""},
		{"up, written with percent signs", app + "/", "%2e%2e/%2e%2e/%2e%2e/%2e%2e/%2e%2e/%2e%2e/%2e%2e/%2e%2e/x", ""},
		{"up, half written with percent signs", app + "/", "/.%2E/.%2e/x", ""},
		{"a dot written with a percent sign", app + "/", "/a/%2e/b", ""},
		// Go finds no server in it, a browser does.
		{"three slashes", app + "/", "///evil.example/x", ""},
		{"an empty part", app + "/", "a//b", ""},
		{"a script", app + "/", "javascript:alert(1)", ""},
		{"data", app + "/", "data:text/html,x", ""},
		{"a name and a password", app + "/", "//user:pass@/x", ""},
		{"a control character", app + "/", "a\tb", ""},
		{"not a reference", app + "/", "%zz", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := leadBack(base, tc.at, tc.location)
			if tc.want == "" {
				if ok {
					t.Errorf("%q was accepted, as %q", tc.location, got)
				}
				return
			}
			if !ok || got != base+tc.want {
				t.Errorf("%q became %q (accepted: %v), wanted %q", tc.location, got, ok, base+tc.want)
			}
		})
	}
}
