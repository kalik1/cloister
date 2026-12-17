package core

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

// remove takes the cluster apart from the outside in: nodes while the control plane can still say goodbye to them,
// then the control plane while its etcd still answers, then everything else. It says when nothing is left.
func (r *clusterRun) remove(ctx context.Context) (done bool, err error) {
	if !controllerutil.ContainsFinalizer(r.hc, v1.Finalizer) {
		return true, nil
	}
	say := func(format string, args ...any) (bool, error) {
		r.hc.Status.Message = fmt.Sprintf(format, args...)
		return false, nil
	}
	if r.hc.Spec.DeletionProtection {
		return say("The deletion waits: the cluster is protected. Turn deletionProtection off to go on")
	}
	ns := &corev1.Namespace{}
	err = r.Get(ctx, client.ObjectKey{Name: r.cpNS()}, ns)
	if err != nil && !absent(err) {
		return false, err
	}
	// A namespace of somebody else is not ours to empty.
	if err == nil && ns.Labels[v1.LabelCluster] == r.hc.Name {
		for i := range r.pools {
			if _, err := deleteAndCheck(ctx, r.Client, &r.pools[i]); err != nil {
				return false, err
			}
		}
		for _, step := range []struct {
			what string
			obj  client.Object
		}{
			// Cluster API removes the Machines first, then its views of the control plane and the infrastructure.
			{"the nodes", newObject(gvkCluster, r.cpNS(), r.hc.Name)},
			{"the control plane", newObject(gvkTenantControlPlane, r.cpNS(), tcpName(r.hc.Name))},
			{"the datastore", newObject(gvkDataStore, "", dataStoreName(r.hc.Name))},
		} {
			gone, err := deleteAndCheck(ctx, r.Client, step.obj)
			if err != nil {
				return false, fmt.Errorf("remove %s: %w", step.what, err)
			}
			if !gone {
				return say("Removing %s", step.what)
			}
		}
		if len(r.pools) > 0 {
			return say("Removing %d node pools", len(r.pools))
		}
	}
	for _, role := range []api.Role{api.RoleAdmin, api.RoleViewer} {
		name := "cloister-" + r.hc.Name + "-" + string(role)
		for _, o := range []client.Object{
			&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}}, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}},
		} {
			if _, err := deleteAndCheck(ctx, r.Client, o); err != nil {
				return false, err
			}
		}
	}
	for _, name := range []string{r.nodesNS(), r.cpNS()} {
		gone, err := r.removeNamespace(ctx, name)
		if err != nil {
			return false, err
		}
		if !gone {
			return say("Removing the namespace %s", name)
		}
	}
	old := r.hc.DeepCopy()
	controllerutil.RemoveFinalizer(r.hc, v1.Finalizer)
	r.event(corev1.EventTypeNormal, "Deleted", "Delete", "Nothing of the cluster is left")
	return true, client.IgnoreNotFound(r.Patch(ctx, r.hc, client.MergeFrom(old)))
}

func (r *clusterRun) removeNamespace(ctx context.Context, name string) (gone bool, err error) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	err = r.Get(ctx, client.ObjectKeyFromObject(ns), ns)
	if absent(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if ns.Labels[v1.LabelCluster] != r.hc.Name {
		return true, nil
	}
	return deleteAndCheck(ctx, r.Client, ns)
}
