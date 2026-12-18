package core

import (
	"os"
	"path/filepath"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// exampleParameters are what a pool of each example provider might ask for: only what has no default.
var exampleParameters = map[string]string{
	"aws.yaml": `{"ami": "ami-0123456789abcdef0"}`,
	"gcp.yaml": `{"image": "projects/my-project/global/images/cluster-api-ubuntu-2404-v1-36-8", "subnet": "nodes"}`,
}

// renderExample makes the two objects that Cloister would make from an example provider.
func renderExample(t *testing.T, file string) (cluster, machines *unstructured.Unstructured) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "providers", file))
	if err != nil {
		t.Fatal(err)
	}
	p := &v1.NodeProvider{}
	if err := yaml.UnmarshalStrict(raw, p); err != nil {
		t.Fatalf("%s is not a NodeProvider: %v", file, err)
	}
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
