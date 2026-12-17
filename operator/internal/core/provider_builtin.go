package core

import (
	"embed"
	"fmt"

	"sigs.k8s.io/yaml"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

//go:embed providers/*.yaml
var providerFiles embed.FS

// builtInProviders are Cloister's own three. Their text lives in providers/, in the form the API takes.
func builtInProviders() ([]*v1.NodeProvider, error) {
	var out []*v1.NodeProvider
	for _, name := range []string{v1.ProviderVM, v1.ProviderPod, v1.ProviderMetal} {
		raw, err := providerFiles.ReadFile("providers/" + name + ".yaml")
		if err != nil {
			return nil, err
		}
		p := &v1.NodeProvider{}
		if err := yaml.UnmarshalStrict(raw, p); err != nil {
			return nil, fmt.Errorf("built-in provider %s: %w", name, err)
		}
		p.Labels = map[string]string{v1.LabelManaged: v1.ManagedBy}
		out = append(out, p)
	}
	return out, nil
}
