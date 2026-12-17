package core

import (
	"context"
	"fmt"
	ctrl "sigs.k8s.io/controller-runtime"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// apply makes objects what the caller wrote, in order, by server-side apply as "cloister". Fields the caller leaves
// out stay with whoever set them.
func apply(ctx context.Context, c client.Client, objs ...client.Object) error {
	for _, obj := range objs {
		u, err := toUnstructured(c.Scheme(), obj)
		if err != nil {
			return err
		}
		err = c.Apply(ctx, client.ApplyConfigurationFromUnstructured(u), client.FieldOwner(v1.FieldOwner), client.ForceOwnership)
		if err != nil {
			return fmt.Errorf("apply %s %s: %w", u.GetKind(), client.ObjectKeyFromObject(u), err)
		}
	}
	return nil
}

func toUnstructured(scheme *runtime.Scheme, obj client.Object) (*unstructured.Unstructured, error) {
	if u, ok := obj.(*unstructured.Unstructured); ok {
		return u.DeepCopy(), nil
	}
	gvk, err := apiutil.GVKForObject(obj, scheme)
	if err != nil {
		return nil, err
	}
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return nil, fmt.Errorf("convert %s %s: %w", gvk.Kind, obj.GetName(), err)
	}
	u := &unstructured.Unstructured{Object: content}
	u.SetGroupVersionKind(gvk)
	// What the API server writes must not be owned by us.
	unstructured.RemoveNestedField(u.Object, "status")
	pruneEmptyTimestamps(u.Object)
	return u, nil
}

// pruneEmptyTimestamps drops the "creationTimestamp: null" of every nested metadata.
func pruneEmptyTimestamps(v any) {
	switch t := v.(type) {
	case map[string]any:
		if ts, ok := t["creationTimestamp"]; ok && ts == nil {
			delete(t, "creationTimestamp")
		}
		for _, child := range t {
			pruneEmptyTimestamps(child)
		}
	case []any:
		for _, child := range t {
			pruneEmptyTimestamps(child)
		}
	}
}

// deleteAndCheck deletes an object if it is there, and says whether it is gone.
func deleteAndCheck(ctx context.Context, c client.Client, obj client.Object) (gone bool, err error) {
	err = c.Get(ctx, client.ObjectKeyFromObject(obj), obj)
	if absent(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if obj.GetDeletionTimestamp() != nil {
		return false, nil
	}
	return false, client.IgnoreNotFound(c.Delete(ctx, obj, client.PropagationPolicy("Background")))
}

// absent reports an object that is not there, or a kind that the cluster does not serve.
// retryConflict comes back in a moment when somebody else changed the object in between: no error worth a log line.
// Status is written whole, not as a patch: a patch leaves out a number that is 0 from the start, and people would
// see an empty column.
func retryConflict(err error) (ctrl.Result, error) {
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}
	return ctrl.Result{}, client.IgnoreNotFound(err)
}

func absent(err error) bool { return apierrors.IsNotFound(err) || meta.IsNoMatchError(err) }
