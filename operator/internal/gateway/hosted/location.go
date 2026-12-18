package hosted

import (
	"net/url"
	"strings"
)

// leadBack turns the Location of an answer into a path of the gateway, under base: the path of the cluster's proxy
// in the gateway's API. at is the path that was asked of the hosted API server.
//
// The gateway works the reference out itself, as a browser would against the path that was asked, and writes the
// result in full. So no browser reads the reference in a way of its own (a backslash, "%2e%2e" and "///host" mean
// one thing to Go and another to a browser), and none can be led above base: to another hosted cluster, or to the
// API of this cluster, with the rights of the person in front of it.
//
// ok is false for a reference to another server, and for one that cannot be read in one way only.
func leadBack(base, at, location string) (led string, ok bool) {
	if strings.Contains(location, `\`) {
		return "", false
	}
	ref, err := url.Parse(location)
	if err != nil || ref.Scheme != "" || ref.Host != "" || ref.Opaque != "" || ref.User != nil {
		return "", false
	}
	// Go drops the ".." that lead above the root, so the result is a path of the hosted API server.
	to := (&url.URL{Path: at}).ResolveReference(ref)
	// The gateway must accept the path when the caller follows it. This also finds what was written as "%2e%2e" and
	// is ".." only now.
	if _, err := checkPath(to.Path); err != nil {
		return "", false
	}
	return (&url.URL{Path: base + to.Path, RawQuery: to.RawQuery, Fragment: to.Fragment}).String(), true
}
