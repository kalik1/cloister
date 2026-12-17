package core

import (
	"reflect"
	"testing"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func TestRenderTemplate(t *testing.T) {
	data := templateData{
		Cluster: map[string]any{"name": "demo"}, Pool: map[string]any{"name": "workers"}, Namespace: "cloister-demo",
		Parameters: map[string]any{"size": int64(40), "type": "m5.large", "tags": map[string]any{"a": "b"}},
	}
	u, err := renderTemplate(&v1.TemplateSpec{APIVersion: "x.io/v1", Kind: "X", Spec: *rawJSON(`{
		"name": "{{ .Cluster.name }}-{{ .Pool.name }}", "type": "{{ .Parameters.type }}", "size": "{{ json .Parameters.size }}",
		"tags": "{{json .Parameters.tags}}", "text": "{{ json .Parameters.size }} GiB", "list": ["{{ .Namespace }}", 3]}`)}, data)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"name": "demo-workers", "type": "m5.large", "size": int64(40), "tags": map[string]any{"a": "b"}, "text": "40 GiB", "list": []any{"cloister-demo", int64(3)},
	}
	if got := u.Object["spec"]; !reflect.DeepEqual(got, want) {
		t.Errorf("got  %#v\nwant %#v", got, want)
	}
	if _, err := renderTemplate(&v1.TemplateSpec{Spec: *rawJSON(`{"a":"{{ .Parameters.nothing }}"}`)}, data); err == nil {
		t.Error("a parameter that does not exist became text")
	}
}
