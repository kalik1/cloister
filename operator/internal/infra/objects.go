package infra

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// maxSecret is a little under what the API server accepts for a Secret's data (1 MiB).
const maxSecret = 1000 << 10

const (
	// roleNodePod and roleNodeVM are the values of LabelRole on node workloads.
	roleNodePod = "node"
	roleNodeVM  = "node-vm"
)

// poolKeys are the labels that tell the nodes of one pool from all others.
var poolKeys = []string{v1.LabelCluster, v1.LabelPool}

// nodeLabels go on everything a driver makes for a node. NetworkPolicies, the console and the watches rely on them.
func nodeLabels(m Machine, role string) map[string]string {
	return map[string]string{
		v1.LabelCluster:          m.Cluster,
		v1.LabelPool:             m.Pool,
		v1.LabelMachine:          m.Name,
		v1.LabelRole:             role,
		v1.LabelManaged:          v1.ManagedBy,
		"app.kubernetes.io/name": "cloister-node",
	}
}

// checkName refuses names that cannot be a label value and a host name.
func checkName(m Machine) error {
	if len(m.Name) > 63 {
		return invalidf("the machine name %s has %d characters and a host name may have 63: use a shorter cluster or pool name", m.Name, len(m.Name))
	}
	return nil
}

// invalidError is a mistake in what the user wrote: waiting does not repair it.
type invalidError struct{ text string }

func (e *invalidError) Error() string { return e.text }

func invalidf(format string, args ...any) error {
	return &invalidError{text: fmt.Sprintf(format, args...)}
}

// bootstrapSecret holds a node's copy of its bootstrap data, in the nodes namespace.
func bootstrapSecret(m Machine, role string, data map[string][]byte) (*corev1.Secret, error) {
	size := 0
	for _, v := range data {
		size += len(v)
	}
	if size > maxSecret {
		return nil, invalidf("the bootstrap data is %d KiB and a Secret holds %d KiB: make the pool's files or commands smaller, or have the node download them", size>>10, maxSecret>>10)
	}
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: secretName(m), Namespace: m.NodesNamespace, Labels: nodeLabels(m, role)},
		Data:       data,
	}, nil
}

func secretName(m Machine) string { return m.Name + "-bootstrap" }

// controlledBy makes a Secret, as the API server stored it, the controller of another object in its namespace.
func controlledBy(secret *unstructured.Unstructured) []metav1.OwnerReference {
	return []metav1.OwnerReference{{
		APIVersion: "v1", Kind: "Secret", Name: secret.GetName(), UID: secret.GetUID(), Controller: ptr.To(true),
	}}
}

// apply writes an object by server-side apply and returns what the API server made of it.
func apply(ctx context.Context, c client.Client, obj client.Object, opts ...client.ApplyOption) (*unstructured.Unstructured, error) {
	gvk, err := apiutil.GVKForObject(obj, c.Scheme())
	if err != nil {
		return nil, err
	}
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return nil, fmt.Errorf("convert %s %s: %w", gvk.Kind, obj.GetName(), err)
	}
	u := &unstructured.Unstructured{Object: content}
	u.SetGroupVersionKind(gvk)
	unstructured.RemoveNestedField(u.Object, "status")
	unstructured.RemoveNestedField(u.Object, "metadata", "creationTimestamp")
	opts = append([]client.ApplyOption{client.FieldOwner(v1.FieldOwner), client.ForceOwnership}, opts...)
	if err := c.Apply(ctx, client.ApplyConfigurationFromUnstructured(u), opts...); err != nil {
		return nil, fmt.Errorf("apply %s %s/%s: %w", gvk.Kind, obj.GetNamespace(), obj.GetName(), err)
	}
	return u, nil
}

// remove deletes an object and says whether it is gone already.
func remove(ctx context.Context, c client.Client, obj client.Object) (gone bool, err error) {
	err = c.Delete(ctx, obj, client.PropagationPolicy(metav1.DeletePropagationBackground))
	if absent(err) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("delete %s/%s: %w", obj.GetNamespace(), obj.GetName(), err)
	}
	return false, nil
}

// absent is true for an object, or a whole kind, that does not exist.
func absent(err error) bool { return apierrors.IsNotFound(err) || isNoMatch(err) }
