package policytest

import (
	"encoding/json"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// rendered is the chart with these values, by kind, namespace and name.
func rendered(t *testing.T, values ...string) map[string]*unstructured.Unstructured {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed: the chart cannot be rendered")
	}
	out := map[string]*unstructured.Unstructured{}
	for _, o := range Render(t, values...) {
		out[o.GetKind()+" "+o.GetNamespace()+"/"+o.GetName()] = o
	}
	return out
}

// k4all and people with plain files put one of the two over the other. Nothing may be left behind on the way to hosted
// clusters, and nothing of the boot server may change on either way: not its pod, its volume or its Service. k4all tells
// the boot server's own objects by their label: they are the ones that cloister-cluster.yaml, the chart with its
// defaults, does not have.
func TestBootServerAloneIsAPartOfTheWhole(t *testing.T) {
	alone, whole, cluster := rendered(t, "hostedClusters.enabled=false"), rendered(t, "boot.enabled=true"), rendered(t)
	for name, o := range alone {
		with, there := whole[name]
		if !there {
			t.Errorf("%s is there only without hosted clusters: turning them on would leave it behind", name)
			continue
		}
		own := o.GetLabels()["app.kubernetes.io/component"] == "boot"
		if (own || o.GetKind() == "CustomResourceDefinition") && !reflect.DeepEqual(o.Object, with.Object) {
			t.Errorf("%s is another one with hosted clusters", name)
		}
		if _, shared := cluster[name]; shared == own {
			t.Errorf("%s: labelled as the boot server's own: %t, in the chart without it: %t", name, own, shared)
		}
	}
	for name, o := range whole {
		if _, there := alone[name]; !there && o.GetLabels()["app.kubernetes.io/component"] == "boot" {
			t.Errorf("%s is missing without hosted clusters", name)
		}
	}
}

func TestBootServerAloneKnowsNothingOfHostedClusters(t *testing.T) {
	for name, o := range rendered(t, "hostedClusters.enabled=false") {
		if o.GetKind() == "CustomResourceDefinition" {
			if !strings.HasSuffix(name, "/hosts.cloister.magesgate.com") && !strings.HasSuffix(name, "/bootmedia.cloister.magesgate.com") &&
				!strings.HasSuffix(name, "/cloisterconfigs.cloister.magesgate.com") && !strings.HasSuffix(name, "/nodeapprovals.k4all.cloister.magesgate.com") {
				t.Errorf("%s: nothing would answer an object of this kind", name)
			}
			continue
		}
		raw, err := json.Marshal(o.Object)
		if err != nil {
			t.Fatal(err)
		}
		for _, other := range []string{"cluster.x-k8s.io", "kamaji", "kubevirt.io", "infrastructure.cloister", "hostedclusters/", "clusterrolebindings", "namespaces"} {
			if strings.Contains(string(raw), `"`+other) || strings.Contains(string(raw), "."+other) {
				t.Errorf("%s names %s", name, other)
			}
		}
		if o.GetKind() == "ClusterRole" && strings.Contains(string(raw), `"secrets"`) {
			t.Errorf("%s may touch Secrets in every namespace", name)
		}
	}
}

// The values of a chart that had no hostedClusters (helm upgrade --reuse-values) mean what they meant.
func TestHostedClustersAreOnWithoutTheValue(t *testing.T) {
	with := rendered(t)
	if without := rendered(t, "hostedClusters=null"); !reflect.DeepEqual(with, without) {
		t.Error("the chart makes something else of values without hostedClusters")
	}
	if _, there := with["Deployment cloister-system/cloister-boot"]; there {
		t.Error("the boot server is on by default")
	}
}
