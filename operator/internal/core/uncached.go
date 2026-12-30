package core

import (
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Uncached are the kinds the manager's client must read straight from the API server. A cache needs the right to
// list and watch a kind in every namespace: nobody should have that for Secrets, and for the others it is not worth
// the memory, since they are read one by one and rarely.
func Uncached() []client.Object {
	out := []client.Object{
		&corev1.Secret{}, &corev1.ConfigMap{}, &corev1.PersistentVolumeClaim{}, &corev1.ResourceQuota{}, &corev1.ServiceAccount{},
		&appsv1.Deployment{}, &appsv1.DaemonSet{}, &batchv1.CronJob{}, &discoveryv1.EndpointSlice{}, &networkingv1.ServiceCIDR{}, &storagev1.StorageClass{},
		&rbacv1.Role{}, &rbacv1.RoleBinding{}, &rbacv1.ClusterRole{}, &rbacv1.ClusterRoleBinding{},
	}
	for _, gvk := range []schema.GroupVersionKind{
		gvkDataStore, gvkMachineSet, gvkMachineHealthCheck, gvkKubeadmTemplate, gvkCloisterMachineTemplate, gvkIngressRouteTCP,
		gvkK4allConfig, gvkIPAddressPool, gvkCalicoPool,
	} {
		out = append(out, newObject(gvk, "", ""))
	}
	return out
}

// UncachedAlone are the kinds read without a cache when hosted clusters are off. The one Service that is read then is
// the boot server's, so no right to list Services is needed.
func UncachedAlone() []client.Object {
	return []client.Object{&corev1.Secret{}, &corev1.Service{}}
}
