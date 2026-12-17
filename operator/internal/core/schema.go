package core

import (
	"encoding/json"
	"fmt"
	"strings"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/defaulting"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

// CheckParameters validates a pool's parameters against its provider's schema, and fills in the defaults: what
// Kubernetes itself does with a custom resource.
func CheckParameters(schemaRaw, params *runtime.RawExtension) (map[string]any, error) {
	values := map[string]any{}
	if params != nil && len(params.Raw) > 0 && string(params.Raw) != "null" {
		var v any
		if err := json.Unmarshal(params.Raw, &v); err != nil {
			return nil, fmt.Errorf("parameters: %w", err)
		}
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("parameters: give names and values")
		}
		normal, err := toJSONValue(m)
		if err != nil {
			return nil, err
		}
		values = normal.(map[string]any)
	}
	if schemaRaw == nil || len(schemaRaw.Raw) == 0 {
		return values, nil
	}
	internal, err := parseSchema(schemaRaw.Raw)
	if err != nil {
		return nil, err
	}
	structural, err := schema.NewStructural(internal)
	if err != nil {
		return nil, fmt.Errorf("the provider's parametersSchema: %w", err)
	}
	defaulting.Default(values, structural)
	validator, _, err := validation.NewSchemaValidator(internal)
	if err != nil {
		return nil, fmt.Errorf("the provider's parametersSchema: %w", err)
	}
	if errs := validation.ValidateCustomResource(field.NewPath("parameters"), values, validator); len(errs) > 0 {
		texts := make([]string, 0, len(errs))
		for _, e := range errs {
			texts = append(texts, e.Error())
		}
		return nil, fmt.Errorf("%s", strings.Join(texts, "; "))
	}
	return values, nil
}

// parseSchema reads an OpenAPI schema. Hints for the console (x-cloister-...) are left out: Kubernetes' types have
// no place for them.
func parseSchema(raw []byte) (*apiextensions.JSONSchemaProps, error) {
	var public apiextensionsv1.JSONSchemaProps
	if err := json.Unmarshal(raw, &public); err != nil {
		return nil, fmt.Errorf("the provider's parametersSchema cannot be read: %w", err)
	}
	var internal apiextensions.JSONSchemaProps
	if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(&public, &internal, nil); err != nil {
		return nil, fmt.Errorf("the provider's parametersSchema: %w", err)
	}
	if internal.Type != "object" {
		return nil, fmt.Errorf("the provider's parametersSchema must have type object")
	}
	return &internal, nil
}
