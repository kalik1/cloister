package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"text/template"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// templateData is what the templates of an external provider see.
type templateData struct {
	Cluster    map[string]any
	Pool       map[string]any
	Parameters map[string]any
	Namespace  string
}

// clusterData is .Cluster: what a cloud needs to know, and nothing secret.
func clusterData(hc *v1.HostedCluster, e *endpoint) map[string]any {
	return map[string]any{
		"name": hc.Name, "version": hc.Spec.KubernetesVersion, "podCIDR": hc.Spec.Networking.PodCIDR,
		"serviceCIDR": hc.Spec.Networking.ServiceCIDR, "endpointHost": e.Address, "endpointPort": int64(e.Port),
	}
}

// renderTemplate makes the object of a TemplateSpec. Its strings are Go templates.
func renderTemplate(t *v1.TemplateSpec, data templateData) (*unstructured.Unstructured, error) {
	var spec any
	if err := json.Unmarshal(t.Spec.Raw, &spec); err != nil {
		return nil, fmt.Errorf("spec is not an object: %w", err)
	}
	out, err := renderValue("spec", spec, data)
	if err != nil {
		return nil, err
	}
	if out, err = toJSONValue(out); err != nil {
		return nil, err
	}
	u := &unstructured.Unstructured{Object: map[string]any{"spec": out}}
	u.SetAPIVersion(t.APIVersion)
	u.SetKind(t.Kind)
	return u, nil
}

func renderValue(path string, v any, data templateData) (any, error) {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, child := range t {
			r, err := renderValue(path+"."+k, child, data)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []any:
		out := make([]any, 0, len(t))
		for i, child := range t {
			r, err := renderValue(fmt.Sprintf("%s[%d]", path, i), child, data)
			if err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, nil
	case string:
		return renderString(path, t, data)
	}
	return v, nil
}

func renderString(path, s string, data templateData) (any, error) {
	if !strings.Contains(s, "{{") {
		return s, nil
	}
	t, err := template.New(path).Option("missingkey=error").Funcs(template.FuncMap{"json": jsonText}).Parse(s)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, data); err != nil {
		return nil, err
	}
	if !isWholeJSON(s) {
		return b.String(), nil
	}
	var v any
	if err := json.Unmarshal(b.Bytes(), &v); err != nil {
		return nil, fmt.Errorf("%s: the result is not JSON: %w", path, err)
	}
	return v, nil
}

// isWholeJSON finds strings that are one {{ json ... }} action: they become the value itself, not its text.
func isWholeJSON(s string) bool {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{{") || !strings.HasSuffix(s, "}}") || strings.Count(s, "{{") != 1 {
		return false
	}
	action := strings.TrimSpace(strings.Trim(strings.TrimSuffix(strings.TrimPrefix(s, "{{"), "}}"), "-"))
	return strings.HasPrefix(action, "json ")
}

func jsonText(v any) (string, error) {
	raw, err := json.Marshal(v)
	return string(raw), err
}
