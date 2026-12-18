package core

import (
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func manifest(t *testing.T, name string) (objs []*unstructured.Unstructured, text string) {
	t.Helper()
	objs, err := renderManifest(name, addonData{Version: "v1.36.8", Server: "https://192.0.2.10:30443", PodCIDR: "10.200.0.0/16", VXLANPort: vxlanPort})
	if err != nil || len(objs) == 0 {
		t.Fatalf("%s: %d objects, %v", name, len(objs), err)
	}
	for _, o := range objs {
		raw, err := o.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		text += string(raw)
	}
	return objs, text
}

func TestManifestsCarryTheirVersion(t *testing.T) {
	for _, name := range []string{addonKubeProxy, addonCalico, addonFlannel, addonMetrics, addonLocalStorage, addonAutoscaler} {
		if _, text := manifest(t, name); !strings.Contains(text, addonVersions[name]) {
			t.Errorf("%s does not contain its version %s: run manifests/update.sh, or correct addonVersions", name, addonVersions[name])
		}
	}
}

func TestPodNetworksAvoidTheOuterPort(t *testing.T) {
	for _, name := range []string{addonCalico, addonFlannel} {
		if _, text := manifest(t, name); !strings.Contains(text, "14789") || !strings.Contains(text, "10.200.0.0/16") {
			t.Errorf("%s does not have the port 14789 and the cluster's pod network", name)
		}
	}
}

func TestDecodeYAML(t *testing.T) {
	objs, err := decodeYAML([]byte("# only a comment\n---\napiVersion: v1\nkind: Namespace\nmetadata: {name: a}\n---\n---\napiVersion: v1\nkind: Namespace\nmetadata: {name: b}\n"))
	if err != nil || len(objs) != 2 {
		t.Errorf("%d objects, %v", len(objs), err)
	}
	if _, err := decodeYAML([]byte("apiVersion: v1\nkind: Namespace\n")); err == nil {
		t.Error("an object without a name was taken")
	}
}

func TestReapplyFindsChanges(t *testing.T) {
	one, _ := manifest(t, addonMetrics)
	two, _ := manifest(t, addonMetrics)
	a, b := addon{Name: addonMetrics, Objects: one}, addon{Name: addonMetrics, Objects: two}
	if a.hash() != b.hash() {
		t.Error("the same manifest has two hashes: it would be applied without end")
	}
	b.Objects[0].SetLabels(map[string]string{"x": "y"})
	if a.hash() == b.hash() {
		t.Error("a change is not seen")
	}
	if !slices.ContainsFunc(a.refs(), func(r objectRef) bool { return r.Kind == "Deployment" && r.Name == "metrics-server" }) {
		t.Error("the list of objects has no Deployment metrics-server")
	}
}

// In a node that is a pod only /var is the node's disk: elsewhere the volumes would be lost with the next start of
// the pod, and would fill the machine below without a limit.
func TestLocalStorageIsOnTheNodesDisk(t *testing.T) {
	_, text := manifest(t, addonLocalStorage)
	if !strings.Contains(text, `/var/lib/local-path-provisioner`) || strings.Contains(text, "/opt/") {
		t.Error("the volumes of local storage are not under /var: see manifests/update.sh")
	}
}
