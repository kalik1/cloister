package core

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func TestBootstrapSpec(t *testing.T) {
	at := func(m map[string]any, path ...string) any {
		v, _, _ := unstructured.NestedFieldNoCopy(m, append([]string{"template", "spec"}, path...)...)
		return v
	}
	p := testPool(v1.ProviderVM)
	p.Spec.PreJoinCommands = []string{"echo mine"}
	vm := bootstrapSpec(p, testProvider(t, v1.ProviderVM), "v1.36.8")
	if cmds, _ := at(vm, "preKubeadmCommands").([]any); len(cmds) != 2 || cmds[0] != installPath+" v1.36.8" || cmds[1] != "echo mine" {
		t.Errorf("commands of a virtual machine: %v", cmds)
	}
	if name := at(vm, "joinConfiguration", "nodeRegistration", "name"); name != placeholderName {
		t.Errorf("node name %v", name)
	}
	pod := bootstrapSpec(testPool(v1.ProviderPod), testProvider(t, v1.ProviderPod), "v1.36.4")
	if at(pod, "files") != nil || at(pod, "preKubeadmCommands") != nil {
		t.Error("a node image has kubeadm already: nothing is to be installed")
	}
	ext := bootstrapSpec(testPool("aws"), &v1.NodeProvider{Spec: v1.NodeProviderSpec{Type: v1.ProviderClusterAPI}}, "v1.36.8")
	if name := at(ext, "joinConfiguration", "nodeRegistration", "name"); name != cloudName {
		t.Errorf("node name in a cloud: %v", name)
	}
}

func testMachine(name, pool string) *unstructured.Unstructured {
	m := newObject(gvkMachine, "cloister-demo", name)
	m.SetLabels(map[string]string{v1.LabelCluster: "demo", v1.LabelPool: pool})
	m.Object["spec"] = map[string]any{"clusterName": "demo"}
	return m
}

func TestMachineRequests(t *testing.T) {
	const replace, remove = v1.AnnotationReplaceMachine, v1.AnnotationRemoveMachine
	for name, c := range map[string]struct {
		annotation, machine string
		change              func(*v1.NodePool)
		event               string
		replicas            int32
		deleted, marked     bool
	}{
		"replace":                  {replace, "workers-1", nil, "NodeReplaced", 2, true, false},
		"replace another pool's":   {replace, "other-1", nil, "ReplaceRefused", 2, false, false},
		"replace one that is gone": {replace, "workers-9", nil, "ReplaceRefused", 2, true, false},
		"replace while paused":     {replace, "workers-1", func(p *v1.NodePool) { p.Spec.Paused = true }, "ReplaceRefused", 2, false, false},
		"remove":                   {remove, "workers-1", nil, "NodeRemoved", 1, false, true},
		"remove another pool's":    {remove, "other-1", nil, "RemoveRefused", 2, false, false},
		"remove with autoscaling, and no MachineDeployment": {remove, "workers-1", func(p *v1.NodePool) { p.Spec.Autoscaling = &v1.AutoscalingSpec{Min: 1, Max: 5} }, "RemoveRefused", 2, false, false},
		"remove below the minimum":                          {remove, "workers-1", func(p *v1.NodePool) { p.Spec.Autoscaling = &v1.AutoscalingSpec{Min: 2, Max: 5} }, "RemoveRefused", 2, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := testPool(v1.ProviderVM)
			p.Annotations = map[string]string{c.annotation: c.machine}
			if c.change != nil {
				c.change(p)
			}
			cl, rec := testClient(t, p, testMachine("workers-1", "workers"), testMachine("other-1", "other")), testEvents()
			if err := cl.Get(t.Context(), client.ObjectKeyFromObject(p), p); err != nil {
				t.Fatal(err)
			}
			r := &poolRun{PoolReconciler: &PoolReconciler{Client: cl, Events: rec}, pool: p, hc: testCluster()}
			if err := r.machineRequests(t.Context()); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-rec.Events:
				if !strings.Contains(got, c.event) {
					t.Errorf("event %q, want %s", got, c.event)
				}
			default:
				t.Error("no event")
			}
			stored := &v1.NodePool{}
			if err := cl.Get(t.Context(), client.ObjectKeyFromObject(p), stored); err != nil {
				t.Fatal(err)
			}
			if len(stored.Annotations) > 0 || *stored.Spec.Replicas != c.replicas {
				t.Errorf("annotations %v, %d replicas, want %d", stored.Annotations, *stored.Spec.Replicas, c.replicas)
			}
			m := newObject(gvkMachine, "cloister-demo", c.machine)
			if gone := absent(cl.Get(t.Context(), client.ObjectKeyFromObject(m), m)); gone != c.deleted {
				t.Errorf("gone %v, want %v", gone, c.deleted)
			}
			if _, marked := m.GetAnnotations()[annotationDeleteMachine]; marked != c.marked {
				t.Errorf("marked %v, want %v", marked, c.marked)
			}
		})
	}
}

func TestRotationHappensOnce(t *testing.T) {
	p := testPool(v1.ProviderVM)
	p.Annotations = map[string]string{v1.AnnotationRotateNow: "1"}
	r := &poolRun{PoolReconciler: &PoolReconciler{Events: testEvents()}, pool: p, md: newObject(gvkMachineDeployment, "cloister-demo", "workers")}
	notes := map[string]string{}
	after := r.rotation(notes)
	if after == "" || notes[annotationRotated] != "1" {
		t.Fatalf("after %q, %v", after, notes)
	}
	r.md.SetAnnotations(notes)
	r.md.Object["spec"] = map[string]any{"rollout": map[string]any{"after": after}}
	p.Annotations["other"] = "changed"
	if again := r.rotation(map[string]string{}); again != after {
		t.Errorf("the same request moved the time from %s to %q: the nodes would be replaced without end", after, again)
	}
	rec := r.Events.(*events.FakeRecorder)
	if n := len(rec.Events); n != 1 {
		t.Errorf("%d events for one request", n)
	}
}
