package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// exampleParameters are what a pool of each example provider might ask for: only what has no default.
var exampleParameters = map[string]string{
	"aws.yaml": `{"ami": "ami-0123456789abcdef0"}`,
	"gcp.yaml": `{"image": "projects/my-project/global/images/cluster-api-ubuntu-2404-v1-36-8", "subnet": "nodes"}`,
}

// readExample reads an example file: the provider, and the role that gives the controller its rights on the
// provider's kinds.
func readExample(t *testing.T, file string) (*v1.NodeProvider, *rbacv1.ClusterRole) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "providers", file))
	if err != nil {
		t.Fatal(err)
	}
	docs, err := decodeYAML(raw)
	if err != nil || len(docs) != 2 || docs[0].GetKind() != "NodeProvider" || docs[1].GetKind() != "ClusterRole" {
		t.Fatalf("%s: %v, %d documents: a NodeProvider and a ClusterRole are expected", file, err, len(docs))
	}
	p, role := &v1.NodeProvider{}, &rbacv1.ClusterRole{}
	for i, into := range []any{p, role} {
		one, err := yaml.Marshal(docs[i].Object)
		if err == nil {
			err = yaml.UnmarshalStrict(one, into)
		}
		if err != nil {
			t.Fatalf("%s, document %d: %v", file, i+1, err)
		}
	}
	return p, role
}

// renderExample makes the two objects that Cloister would make from an example provider.
func renderExample(t *testing.T, file string) (cluster, machines *unstructured.Unstructured) {
	t.Helper()
	p, _ := readExample(t, file)
	if reason, why := providerProblem(p, &v1.CloisterConfig{}); reason != "" || p.Spec.Type != v1.ProviderClusterAPI || p.Spec.ClusterTemplate == nil {
		t.Fatalf("%s: %s %s", file, reason, why)
	}
	params, err := CheckParameters(p.Spec.ParametersSchema, rawJSON(exampleParameters[file]))
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	if _, err := CheckParameters(p.Spec.ParametersSchema, rawJSON(`{}`)); err == nil {
		t.Errorf("%s takes a pool that names no machine image", file)
	}
	data := templateData{
		Cluster: clusterData(testCluster(), &endpoint{Address: "192.0.2.10", Port: 6443}), Namespace: "cloister-demo",
		Pool: map[string]any{"name": "workers", "version": "v1.36.8"}, Parameters: map[string]any{},
	}
	// The cluster's object is made without parameters.
	if cluster, err = renderTemplate(p.Spec.ClusterTemplate, data); err != nil {
		t.Fatalf("%s: clusterTemplate: %v", file, err)
	}
	data.Parameters = params
	if machines, err = renderTemplate(p.Spec.MachineTemplate, data); err != nil {
		t.Fatalf("%s: machineTemplate: %v", file, err)
	}
	return cluster, machines
}

// The examples are read by people who copy them: they must at least be what Cloister takes and can fill in.
func TestExampleProviders(t *testing.T) {
	for file := range exampleParameters {
		cluster, machines := renderExample(t, file)
		host, _, _ := unstructured.NestedString(cluster.Object, "spec", "controlPlaneEndpoint", "host")
		port, _, _ := unstructured.NestedInt64(cluster.Object, "spec", "controlPlaneEndpoint", "port")
		if host != "192.0.2.10" || port != 6443 {
			t.Errorf("%s: the nodes are sent to %s:%d, not to the hosted API server", file, host, port)
		}
		if spec, found, _ := unstructured.NestedMap(machines.Object, "spec", "template", "spec"); !found || spec["instanceType"] == "" {
			t.Errorf("%s: the machine template has no machine: %v", file, machines.Object)
		}
	}
}

// may says whether the rules allow a verb on a resource of a group.
func may(rules []rbacv1.PolicyRule, group, resource, verb string) bool {
	for _, r := range rules {
		if slices.Contains(r.APIGroups, group) && slices.Contains(r.Resources, resource) && slices.Contains(r.Verbs, verb) {
			return true
		}
	}
	return false
}

// A provider from outside brings kinds that the controller has no rights on. The example must bring those rights too,
// in a role that Kubernetes adds to the controller's: without it no node is ever made. And not more than is used.
func TestExampleProvidersBringTheControllersRights(t *testing.T) {
	for file := range exampleParameters {
		p, role := readExample(t, file)
		if role.Labels["cloister.magesgate.com/aggregate-to-controller"] != "true" || role.AggregationRule != nil {
			t.Errorf("%s: the ClusterRole %s is not added to the controller's role: labels %v", file, role.Name, role.Labels)
		}
		want := map[*v1.TemplateSpec][]string{
			p.Spec.ClusterTemplate: {"create", "patch"},
			p.Spec.MachineTemplate: {"get", "list", "create", "patch", "delete"},
		}
		granted := 0
		for template, verbs := range want {
			gv, err := schema.ParseGroupVersion(template.APIVersion)
			if err != nil {
				t.Fatal(err)
			}
			resource := strings.ToLower(template.Kind) + "s"
			for _, verb := range verbs {
				granted++
				if !may(role.Rules, gv.Group, resource, verb) {
					t.Errorf("%s: the controller may not %s %s.%s", file, verb, resource, gv.Group)
				}
			}
		}
		given := 0
		for _, r := range role.Rules {
			given += len(r.APIGroups) * len(r.Resources) * len(r.Verbs)
			if slices.Contains(r.Verbs, "*") || slices.Contains(r.Resources, "*") || slices.Contains(r.APIGroups, "*") || len(r.ResourceNames) > 0 || len(r.NonResourceURLs) > 0 {
				t.Errorf("%s: the rule %+v is wider than what the controller does", file, r)
			}
		}
		if given != granted {
			t.Errorf("%s: the role gives %d rights, and the controller uses %d", file, given, granted)
		}
	}
}

// The example clusters are applied as they are, namespace first. Cloister takes a namespace that exists only when
// it says whose it is: an example without that leaves its cluster waiting for ever.
func TestExampleClustersCanBeApplied(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "examples", "clusters", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no example cluster was found: %v", err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		docs, err := decodeYAML(raw)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		cluster, pools := "", 0
		for _, d := range docs {
			if d.GetKind() == "HostedCluster" {
				cluster = d.GetName()
			}
		}
		if cluster == "" {
			t.Fatalf("%s has no HostedCluster", file)
		}
		for _, d := range docs {
			switch d.GetKind() {
			case "NodePool":
				pools++
				if d.GetNamespace() != v1.ControlPlaneNamespace(cluster) {
					t.Errorf("%s: the pool %s is in %s, not in the namespace of its cluster", file, d.GetName(), d.GetNamespace())
				}
			case "Namespace":
				ns := &corev1.Namespace{}
				if err := runtime.DefaultUnstructuredConverter.FromUnstructured(d.Object, ns); err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				r := &clusterRun{ClusterReconciler: &ClusterReconciler{Client: testClient(t, ns)}, hc: &v1.HostedCluster{ObjectMeta: metav1.ObjectMeta{Name: cluster}}}
				if ns.Name != v1.ControlPlaneNamespace(cluster) {
					t.Errorf("%s makes the namespace %s, which is not the one of its cluster", file, ns.Name)
				}
				if err := r.claimNamespace(t.Context(), ns.Name); err != nil {
					t.Errorf("%s: Cloister refuses the namespace the example makes: %v", file, err)
				}
			}
		}
		if pools == 0 {
			t.Errorf("%s has no pool: this test looks at nothing", file)
		}
	}
}
