package infra

import (
	"slices"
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

// nodeImageFor picks the image of a pod node: the newest patch not above the wanted one, else the oldest of that
// minor (Kubernetes' version rules between kubelet and API server look at the minor only). For a minor newer than
// this table it trusts that the exact version exists.
func nodeImageFor(version string) (string, error) {
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) != 3 {
		return "", invalidf("the Kubernetes version %q is not like v1.36.4", version)
	}
	minor, err1 := strconv.Atoi(parts[1])
	patch, err2 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil {
		return "", invalidf("the Kubernetes version %q is not like v1.36.4", version)
	}
	known, ok := nodeImagePatches[minor]
	if !ok {
		return nodeImage + version, nil
	}
	best := known[0]
	for _, p := range slices.Backward(known) {
		if p <= patch {
			best = p
			break
		}
	}
	return nodeImage + "v1." + strconv.Itoa(minor) + "." + strconv.Itoa(best), nil
}
