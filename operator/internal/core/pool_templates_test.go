package core

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// throughCache stands for the manager's client. A kind that the controller may not watch in every namespace must not
// be read through it: in the controller that read starts such a watch, which is refused, and waits for it without end.
type throughCache struct {
	client.Client
	t *testing.T
}

func (c throughCache) refuse(obj runtime.Object) {
	c.t.Helper()
	if gvk := obj.GetObjectKind().GroupVersionKind(); gvk.Group == "infrastructure.cluster.x-k8s.io" {
		c.t.Errorf("%s is read through the cache, which would watch it in every namespace", gvk.Kind)
	}
}

func (c throughCache) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	c.t.Helper()
	c.refuse(obj)
	return c.Client.Get(ctx, key, obj, opts...)
}

func (c throughCache) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	c.t.Helper()
	c.refuse(list)
	return c.Client.List(ctx, list, opts...)
}

// The machine template of another Cluster API provider is made once, found again, and removed when nothing uses it,
// and never through the cache.
func TestTemplatesOfAnotherProvider(t *testing.T) {
	provider, _ := readExample(t, "aws.yaml")
	_, machines := renderExample(t, "aws.yaml")
	machines.SetNamespace("cloister-demo")
	direct := testClient(t)
	pool := testPool(provider.Name)
	r := &poolRun{PoolReconciler: &PoolReconciler{Client: throughCache{Client: direct, t: t}, Reader: direct, Events: testEvents()}, pool: pool, hc: testCluster(), provider: provider}
	for range 2 {
		if err := r.ensureTemplate(t.Context(), machines); err != nil {
			t.Fatal(err)
		}
	}
	templates := func() []string {
		l := &unstructured.UnstructuredList{}
		l.SetGroupVersionKind(machines.GroupVersionKind())
		if err := direct.List(t.Context(), l, client.InNamespace("cloister-demo")); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, i := range l.Items {
			names = append(names, i.GetName())
		}
		return names
	}
	if got := templates(); len(got) != 1 || got[0] != machines.GetName() {
		t.Fatalf("templates %v, want the one %s", got, machines.GetName())
	}
	// The pool's parameters change: a new template, and the old one goes once no MachineSet names it.
	old := machines.DeepCopy()
	if err := unstructured.SetNestedField(machines.Object, "m6i.xlarge", "spec", "template", "spec", "instanceType"); err != nil {
		t.Fatal(err)
	}
	if err := r.ensureTemplate(t.Context(), machines); err != nil {
		t.Fatal(err)
	}
	if got := templates(); len(got) != 2 || machines.GetName() == old.GetName() {
		t.Fatalf("templates %v after a change of the parameters", got)
	}
	if err := r.collectTemplates(t.Context(), []*unstructured.Unstructured{machines}); err != nil {
		t.Fatal(err)
	}
	if got := templates(); len(got) != 1 || got[0] != machines.GetName() {
		t.Errorf("templates %v, want only the new one %s", got, machines.GetName())
	}
}
