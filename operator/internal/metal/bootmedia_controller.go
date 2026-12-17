package metal

import (
	"context"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/media"
)

// mediaReconciler shows whether a BootMedia can be used. The boot server writes the other half of the status (the
// image), each with a field owner of its own.
type mediaReconciler struct {
	client    client.Client
	namespace string
	now       func() time.Time
}

const mediaStatusOwner = "cloister-bootmedia"

func (r *mediaReconciler) setup(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).Named("bootmedia").
		For(&v1alpha1.BootMedia{}).
		Watches(&v1alpha1.Host{}, handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
			h, ok := o.(*v1alpha1.Host)
			if !ok || h.Status.BootMedia == "" {
				return nil
			}
			return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: h.Namespace, Name: h.Status.BootMedia}}}
		})).
		Watches(&v1alpha1.CloisterConfig{}, handler.EnqueueRequestsFromMapFunc(r.all)).
		Complete(r)
}

// all wakes every media: their lifetime may have changed.
func (r *mediaReconciler) all(ctx context.Context, _ client.Object) []reconcile.Request {
	list := &v1alpha1.BootMediaList{}
	if err := r.client.List(ctx, list, client.InNamespace(r.namespace)); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "cannot list the boot media")
		return nil
	}
	var out []reconcile.Request
	for i := range list.Items {
		out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
	}
	return out
}

func (r *mediaReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	m := &v1alpha1.BootMedia{}
	if err := r.client.Get(ctx, req.NamespacedName, m); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if m.Namespace != r.namespace || !m.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	lifetime, err := mediaLifetime(ctx, r.client)
	if err != nil {
		return ctrl.Result{}, err
	}
	hosts := &v1alpha1.HostList{}
	if err := r.client.List(ctx, hosts, client.InNamespace(m.Namespace)); err != nil {
		return ctrl.Result{}, err
	}
	count := int32(0)
	for _, h := range hosts.Items {
		if h.Status.BootMedia == m.Name {
			count++
		}
	}
	now, ends := r.now(), media.ExpiresAt(m, lifetime)
	phase, message := media.Phase(m, lifetime, now)
	again := ctrl.Result{}
	if left := ends.Sub(now); left > 0 {
		again.RequeueAfter = left + time.Second
	}
	was := m.Status
	if was.Phase == phase && was.Message == message && was.Hosts == count && was.ExpiresAt != nil && was.ExpiresAt.Time.Equal(ends.Truncate(time.Second)) {
		return again, nil
	}
	u := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": m.Name, "namespace": m.Namespace},
		"status": map[string]any{
			"phase": phase, "message": message, "hosts": int64(count),
			"expiresAt": metav1.NewTime(ends).UTC().Format(time.RFC3339),
		},
	}}
	u.SetGroupVersionKind(v1alpha1.GroupVersion.WithKind("BootMedia"))
	err = r.client.Status().Patch(ctx, u, client.Apply, client.FieldOwner(mediaStatusOwner), client.ForceOwnership)
	return again, client.IgnoreNotFound(err)
}

func mediaLifetime(ctx context.Context, c client.Reader) (int32, error) {
	cfg := &v1alpha1.CloisterConfig{}
	if err := c.Get(ctx, client.ObjectKey{Name: v1alpha1.ConfigName}, cfg); err != nil {
		return 0, client.IgnoreNotFound(err)
	}
	return cfg.Spec.Metal.MediaLifetimeHours, nil
}
