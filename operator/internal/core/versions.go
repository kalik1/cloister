package core

import (
	"fmt"

	"k8s.io/apimachinery/pkg/util/version"
)

// release is a Kubernetes minor this version of Cloister offers, with the parts that go with it.
type release struct {
	// Kubernetes is the newest patch known when this Cloister was released.
	Kubernetes string
	// NodeImage is the newest kindest/node tag of the minor, for pod nodes.
	NodeImage string
	// Etcd is the image tag kubeadm pairs with the minor.
	Etcd string
	// Konnectivity of the minor.
	Konnectivity string
	// Autoscaler of the minor.
	Autoscaler string
}

// releases, newest first. Bounded by Kamaji (kubeadm 1.37) above.
var releases = []release{
	{Kubernetes: "v1.37.4", NodeImage: "v1.37.0", Etcd: "3.7.0-0", Konnectivity: "v0.37.3", Autoscaler: "v1.37.0"},
	{Kubernetes: "v1.36.8", NodeImage: "v1.36.4", Etcd: "3.6.8-0", Konnectivity: "v0.36.0", Autoscaler: "v1.36.2"},
	{Kubernetes: "v1.35.12", NodeImage: "v1.35.8", Etcd: "3.6.6-0", Konnectivity: "v0.35.0", Autoscaler: "v1.35.3"},
}

// maxKubeletSkew is how many minors a kubelet may be behind its API server.
const maxKubeletSkew = 3

// offeredVersions are the versions the console lists: for every minor the newest patch, then the patch that has a
// ready node image, so that pod pools can run the very version of the control plane.
func offeredVersions() []string {
	var out []string
	for _, r := range releases {
		out = append(out, r.Kubernetes)
		if r.NodeImage != r.Kubernetes {
			out = append(out, r.NodeImage)
		}
	}
	return out
}

// releaseFor finds the release of a version's minor.
func releaseFor(v string) (release, error) {
	want, err := version.ParseSemantic(v)
	if err != nil {
		return release{}, fmt.Errorf("%q is not a Kubernetes version: write it as v1.36.4", v)
	}
	for _, r := range releases {
		if want.Major() == 1 && version.MustParseSemantic(r.Kubernetes).Minor() == want.Minor() {
			return r, nil
		}
	}
	first, last := version.MustParseSemantic(releases[len(releases)-1].Kubernetes), version.MustParseSemantic(releases[0].Kubernetes)
	return release{}, fmt.Errorf("this Cloister does not support Kubernetes %s: it runs 1.%d to 1.%d", v, first.Minor(), last.Minor())
}

// ValidateUpgrade checks a move of the control plane from one version to another. An empty from is a new cluster.
func ValidateUpgrade(from, to string) error {
	if _, err := releaseFor(to); err != nil {
		return err
	}
	if from == "" || from == to {
		return nil
	}
	a, err := version.ParseSemantic(from)
	if err != nil {
		return fmt.Errorf("the running version %q cannot be read: %w", from, err)
	}
	b := version.MustParseSemantic(to)
	switch {
	case b.LessThan(a):
		return fmt.Errorf("the cluster runs %s and cannot go down to %s", from, to)
	case b.Minor() > a.Minor()+1:
		return fmt.Errorf("the cluster runs %s: go to 1.%d before %s, one minor at a time", from, a.Minor()+1, to)
	}
	return nil
}

// ValidateSkew checks a pool's version against its control plane's.
func ValidateSkew(controlPlane, kubelet string) error {
	cp, err := version.ParseSemantic(controlPlane)
	if err != nil {
		return fmt.Errorf("the control plane's version %q cannot be read: %w", controlPlane, err)
	}
	k, err := version.ParseSemantic(kubelet)
	if err != nil {
		return fmt.Errorf("%q is not a Kubernetes version: write it as v1.36.4", kubelet)
	}
	switch {
	case cp.LessThan(k):
		return fmt.Errorf("nodes cannot run %s: the control plane runs %s, and nodes are never newer", kubelet, controlPlane)
	case cp.Minor() > k.Minor()+maxKubeletSkew:
		return fmt.Errorf("nodes cannot run %s: the control plane runs %s, and nodes are at most %d minors older", kubelet, controlPlane, maxKubeletSkew)
	}
	return nil
}
