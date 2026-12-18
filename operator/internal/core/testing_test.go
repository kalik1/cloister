package core

import (
	"context"
	"encoding/json"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// testClient is a fake API server that also knows the kinds of other projects.
func testClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{clientgoscheme.AddToScheme, v1.AddToScheme, infrav1.AddToScheme} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, gvk := range []schema.GroupVersionKind{gvkMachine, gvkMachineDeployment, gvkMachineSet, gvkCluster, gvkTenantControlPlane, gvkDataStore} {
		s.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		s.AddKnownTypeWithName(gvk.GroupVersion().WithKind(gvk.Kind+"List"), &unstructured.UnstructuredList{})
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).WithStatusSubresource(&v1.HostedCluster{}, &v1.NodePool{}).
		WithInterceptorFuncs(interceptor.Funcs{Apply: applyOnce}).Build()
}

// applyOnce stands in for server-side apply, which the fake API server cannot do for a mix of typed and other kinds:
// an object that is there already stays as it is.
func applyOnce(ctx context.Context, c client.WithWatch, obj runtime.ApplyConfiguration, _ ...client.ApplyOption) error {
	raw, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	u := &unstructured.Unstructured{}
	if err := u.UnmarshalJSON(raw); err != nil {
		return err
	}
	if err := c.Create(ctx, u); !apierrors.IsAlreadyExists(err) {
		return err
	}
	return nil
}

func testEvents() *events.FakeRecorder { return events.NewFakeRecorder(50) }

// testCluster is a valid cluster as the API server would store it.
func testCluster() *v1.HostedCluster {
	return &v1.HostedCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "demo", Finalizers: []string{v1.Finalizer}},
		Spec: v1.HostedClusterSpec{
			KubernetesVersion: "v1.36.8",
			ControlPlane:      v1.ControlPlaneSpec{Replicas: 2},
			Etcd:              v1.EtcdSpec{Replicas: 3},
			Endpoint:          v1.EndpointSpec{Type: v1.EndpointNodePort},
			Networking:        v1.NetworkingSpec{PodCIDR: "10.244.0.0/16", ServiceCIDR: "10.112.0.0/16", DNSDomain: "cluster.local", CNI: v1.CNICalico},
		},
		Status: v1.HostedClusterStatus{Version: "v1.36.8", Endpoint: "https://192.0.2.10:30443"},
	}
}

func testPool(provider string) *v1.NodePool {
	n := int32(2)
	return &v1.NodePool{
		ObjectMeta: metav1.ObjectMeta{Name: "workers", Namespace: "cloister-demo", Finalizers: []string{v1.Finalizer}},
		Spec:       v1.NodePoolSpec{ClusterName: "demo", Provider: provider, Replicas: &n},
	}
}

func testProvider(t *testing.T, name string) *v1.NodeProvider {
	t.Helper()
	all, err := builtInProviders()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range all {
		if p.Name == name {
			p.Status.Ready = true
			return p
		}
	}
	t.Fatalf("no built-in provider %s", name)
	return nil
}
