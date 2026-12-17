package infra

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/cloudconfig"
)

const bootstrapText = `## template: jinja
#cloud-config

write_files:
-   path: /run/kubeadm/kubeadm-join-config.yaml
    owner: root:root
    permissions: '0640'
    content: |
      ---
      nodeRegistration:
        name: CLOISTER_NODE_NAME
        kubeletExtraArgs: [{name: provider-id, value: CLOISTER_PROVIDER_ID}]
runcmd:
  - "echo pre"
  - kubeadm join --config /run/kubeadm/kubeadm-join-config.yaml  && echo success > /run/cluster-api/bootstrap-success.complete
users:
  - name: cloister
    sudo: ALL=(ALL) NOPASSWD:ALL
    ssh_authorized_keys:
      - ssh-ed25519 AAAA someone
`

func testMachine(t *testing.T, driver, parameters string) Machine {
	t.Helper()
	cfg, err := cloudconfig.Parse([]byte(bootstrapText))
	if err != nil {
		t.Fatal(err)
	}
	return Machine{
		Cluster: "demo", Pool: "workers", Name: "workers-abc12-xyz", NodesNamespace: "cloister-demo-nodes",
		KubernetesVersion: "v1.36.4", Parameters: []byte(parameters), Bootstrap: cfg, BootstrapRaw: []byte(bootstrapText),
		Object: &infrav1.CloisterMachine{
			ObjectMeta: metav1.ObjectMeta{Name: "workers-abc12-xyz", Namespace: "cloister-demo"},
			Spec:       infrav1.CloisterMachineSpec{Driver: driver},
		},
	}
}

func testScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{clientgoscheme.AddToScheme, infrav1.AddToScheme, v1.AddToScheme} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, gvk := range []schema.GroupVersionKind{kindCluster, kindMachine, kindTenantControlPlane, kindVM, kindVMI} {
		s.AddKnownTypeWithName(gvk, newObject(gvk, "", ""))
		s.AddKnownTypeWithName(gvk.GroupVersion().WithKind(gvk.Kind+"List"), listOf(gvk))
	}
	return s
}

func testClient(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) client.WithWatch {
	t.Helper()
	return fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(objs...).WithInterceptorFuncs(funcs).
		WithStatusSubresource(&infrav1.CloisterMachine{}, &infrav1.CloisterCluster{}, &infrav1.CloisterControlPlane{}, &corev1.Pod{}).Build()
}

func listOf(gvk schema.GroupVersionKind) *unstructured.UnstructuredList {
	l := &unstructured.UnstructuredList{}
	l.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
	return l
}
