package infra

import (
	"fmt"
	"strconv"
	"strings"
)

const nodeImage = "docker.io/kindest/node:"

// nodeImagePatches are the patch releases kindest/node has an image for, oldest first, by minor. The project does not
// build every Kubernetes patch.
var nodeImagePatches = map[int][]int{
	32: {0, 1, 2, 3, 5, 8, 11},
	33: {0, 1, 2, 4, 7, 12},
	34: {0, 2, 3, 8, 11},
	35: {0, 1, 5, 8},
	36: {1, 4},
	37: {0},
}

// PodNodeVersion is the Kubernetes version a pod node really runs when the pool wants version: the newest patch with an
// image that is not above it, else the oldest of that minor (Kubernetes' version rules between kubelet and API server
// look at the minor only). For a minor newer than this table it trusts that the exact version exists.
//
// The NodePool controller writes it into the Machines: Cluster API compares a Machine's version with its kubelet's.
func PodNodeVersion(version string) (string, error) {
	major, rest, _ := strings.Cut(version, ".")
	minorText, patchText, ok := strings.Cut(rest, ".")
	minor, err1 := strconv.Atoi(minorText)
	patch, err2 := strconv.Atoi(patchText)
	if major != "v1" || !ok || err1 != nil || err2 != nil {
		return "", invalidf("the Kubernetes version %q is not like v1.36.4", version)
	}
	known, ok := nodeImagePatches[minor]
	if !ok {
		return version, nil
	}
	best := known[0]
	for _, p := range known {
		if p <= patch {
			best = p
		}
	}
	return fmt.Sprintf("v1.%d.%d", minor, best), nil
}

// nodeImageFor is the image of a pod node.
func nodeImageFor(version string) (string, error) {
	v, err := PodNodeVersion(version)
	if err != nil {
		return "", err
	}
	return nodeImage + v, nil
}
