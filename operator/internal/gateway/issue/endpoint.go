package issue

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

var hostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// endpoint returns the host:port where people and machines reach the hosted API server. The value goes into files and
// into a shell script, so only a plain name or address passes.
func endpoint(hc *cloisterv1.HostedCluster) (string, error) {
	if hc.Status.Endpoint == "" {
		return "", apierrors.NewServiceUnavailable(fmt.Sprintf("%s has no address yet: wait until it is ready", hc.Name))
	}
	u, err := url.Parse(hc.Status.Endpoint)
	if err == nil && u.Scheme == "https" && u.Port() != "" && (u.Path == "" || u.Path == "/") && u.User == nil {
		port, portErr := strconv.Atoi(u.Port())
		if portErr == nil && port > 0 && port < 65536 && (net.ParseIP(u.Hostname()) != nil || hostName.MatchString(u.Hostname())) {
			return net.JoinHostPort(u.Hostname(), u.Port()), nil
		}
	}
	return "", apierrors.NewServiceUnavailable(fmt.Sprintf("the address in the status of %s is not https://host:port", hc.Name))
}
