package infra

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// fakeDriver answers what the test tells it to and remembers what it was asked.
type fakeDriver struct {
	state   State
	err     error
	gone    bool
	ensured []Machine
	deleted []Machine
}

func (d *fakeDriver) Ensure(_ context.Context, m Machine) (State, error) {
	d.ensured = append(d.ensured, m)
	return d.state, d.err
}

func (d *fakeDriver) Delete(_ context.Context, m Machine) (bool, error) {
	d.deleted = append(d.deleted, m)
	return d.gone, d.err
}

// world is a cluster "demo" with one machine, ready to be made into a node.
type world struct {
	machine   *infrav1.CloisterMachine
	owner     *unstructured.Unstructured
	cluster   *unstructured.Unstructured
	bootstrap *corev1.Secret
}

func newWorld() *world {
	labels := map[string]string{v1.LabelCluster: "demo", v1.LabelPool: "workers", capiClusterLabel: "demo"}
	return &world{
		machine: &infrav1.CloisterMachine{
			ObjectMeta: metav1.ObjectMeta{Name: "m1", Namespace: "cloister-demo", Labels: labels,
				OwnerReferences: []metav1.OwnerReference{{APIVersion: "cluster.x-k8s.io/v1beta2", Kind: "Machine", Name: "machine-1", UID: "u1"}}},
			Spec: infrav1.CloisterMachineSpec{Driver: "pod", Parameters: runtime.RawExtension{Raw: []byte(`{"cpu":"1"}`)}},
		},
		owner: object(newObject(kindMachine, "cloister-demo", "machine-1"),
			`{"spec":{"clusterName":"demo","version":"v1.36.4","bootstrap":{"dataSecretName":"boot"},
			"infrastructureRef":{"apiGroup":"infrastructure.cloister.magesgate.com","kind":"CloisterMachine","name":"m1"}}}`),
		cluster: object(newObject(kindCluster, "cloister-demo", "demo"), `{"status":{"initialization":{"infrastructureProvisioned":true}}}`),
		bootstrap: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "boot", Namespace: "cloister-demo"},
			Data: map[string][]byte{"value": []byte(bootstrapText), "format": []byte("cloud-config")}},
	}
}

func (w *world) run(t *testing.T, d Driver, times int) (*infrav1.CloisterMachine, ctrl.Result, error) {
	t.Helper()
	var objs []client.Object
	objs = append(objs, w.machine)
	if w.owner != nil {
		objs = append(objs, w.owner)
	}
	if w.cluster != nil {
		objs = append(objs, w.cluster)
	}
	if w.bootstrap != nil {
		objs = append(objs, w.bootstrap)
	}
	c := testClient(t, interceptor.Funcs{}, objs...)
	r := &machineReconciler{Client: c, live: c, drivers: map[string]Driver{"pod": d}}
	key := client.ObjectKeyFromObject(w.machine)
	var res ctrl.Result
	var err error
	for range times {
		res, err = r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key})
	}
	got := &infrav1.CloisterMachine{}
	if gerr := c.Get(context.Background(), key, got); apierrors.IsNotFound(gerr) {
		return nil, res, err
	} else if gerr != nil {
		t.Fatal(gerr)
	}
	return got, res, err
}

func readyReason(m *infrav1.CloisterMachine) string {
	if c := meta.FindStatusCondition(m.Status.Conditions, v1.ConditionReady); c != nil {
		return c.Reason
	}
	return ""
}

func TestMachineBecomesANode(t *testing.T) {
	d := &fakeDriver{state: State{Provisioned: true, Workload: "Pod/cloister-demo-nodes/m1", Addresses: addresses("m1", []string{"10.0.0.1"})}}
	m, res, err := newWorld().run(t, d, 1)
	if err != nil || res.RequeueAfter != settledInterval {
		t.Fatalf("%v %v", res, err)
	}
	if m.Spec.ProviderID != "cloister://pod/demo/m1" || !ptr.Deref(m.Status.Initialization.Provisioned, false) {
		t.Errorf("not reported: %+v %+v", m.Spec, m.Status)
	}
	if len(m.Status.Addresses) != 2 || m.Status.Workload == "" || !meta.IsStatusConditionTrue(m.Status.Conditions, v1.ConditionReady) {
		t.Errorf("status: %+v", m.Status)
	}
	if !slices.Contains(m.Finalizers, v1.Finalizer) {
		t.Error("no finalizer: the node would outlive its machine")
	}
	got := d.ensured[0]
	if got.Cluster != "demo" || got.Pool != "workers" || got.NodesNamespace != "cloister-demo-nodes" || got.KubernetesVersion != "v1.36.4" ||
		string(got.Parameters) != `{"cpu":"1"}` || got.Bootstrap == nil || len(got.SSHAuthorizedKeys) != 1 {
		t.Errorf("the driver got %+v", got)
	}
}

func TestMachineWaits(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*world)
		reason string
	}{
		"no owner":          {func(w *world) { w.machine.OwnerReferences = nil }, "WaitingForMachine"},
		"owner gone":        {func(w *world) { w.owner = nil }, "WaitingForMachine"},
		"no cluster":        {func(w *world) { w.cluster = nil }, "WaitingForCluster"},
		"no endpoint":       {func(w *world) { w.cluster.Object["status"] = map[string]any{} }, "WaitingForCluster"},
		"no bootstrap":      {func(w *world) { unstructured.RemoveNestedField(w.owner.Object, "spec", "bootstrap") }, "WaitingForBootstrapData"},
		"ignition":          {func(w *world) { w.bootstrap.Data["format"] = []byte("ignition") }, "InvalidBootstrapData"},
		"broken bootstrap":  {func(w *world) { w.bootstrap.Data["value"] = []byte("hello") }, "InvalidBootstrapData"},
		"driver not there":  {func(w *world) { w.machine.Spec.Driver = "metal" }, "DriverNotAvailable"},
		"another's cluster": {func(w *world) { w.machine.Labels[v1.LabelCluster] = "victim" }, "Invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			w, d := newWorld(), &fakeDriver{}
			tc.change(w)
			m, _, err := w.run(t, d, 1)
			if err != nil {
				t.Fatal(err)
			}
			if readyReason(m) != tc.reason || len(d.ensured) != 0 {
				t.Errorf("reason %s, driver asked %d times", readyReason(m), len(d.ensured))
			}
		})
	}
}

func TestMachinePaused(t *testing.T) {
	for name, change := range map[string]func(*world){
		"cluster":    func(w *world) { w.cluster.Object["spec"] = map[string]any{"paused": true} },
		"annotation": func(w *world) { w.machine.Annotations = map[string]string{capiPaused: ""} },
		"deleting": func(w *world) {
			w.cluster.Object["spec"] = map[string]any{"paused": true}
			w.machine.DeletionTimestamp, w.machine.Finalizers = ptr.To(metav1.Now()), []string{v1.Finalizer}
		},
		// The owner Machine names the cluster before the labels do, or instead of them.
		"cluster, machine without labels": func(w *world) {
			w.cluster.Object["spec"] = map[string]any{"paused": true}
			w.machine.Labels = nil
		},
		"cluster, machine without Cluster API's label": func(w *world) {
			w.cluster.Object["spec"] = map[string]any{"paused": true}
			delete(w.machine.Labels, capiClusterLabel)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, d := newWorld(), &fakeDriver{gone: true}
			change(w)
			m, _, err := w.run(t, d, 1)
			if err != nil {
				t.Fatal(err)
			}
			if len(d.ensured)+len(d.deleted) != 0 || m == nil || !meta.IsStatusConditionTrue(m.Status.Conditions, conditionPaused) {
				t.Errorf("a paused machine was worked on: %+v", m)
			}
		})
	}
}

// A machine that only its owner ties to a cluster is still a machine of that cluster.
func TestMachineWithoutLabels(t *testing.T) {
	for name, labels := range map[string]map[string]string{
		"none":            nil,
		"Cloister's only": {v1.LabelCluster: "demo", v1.LabelPool: "workers"},
	} {
		t.Run(name, func(t *testing.T) {
			w, d := newWorld(), &fakeDriver{state: State{Provisioned: true}}
			w.machine.Labels = labels
			m, _, err := w.run(t, d, 1)
			if err != nil || len(d.ensured) != 1 || d.ensured[0].Cluster != "demo" || readyReason(m) != "Running" {
				t.Errorf("%v, driver asked %d times, %s", err, len(d.ensured), readyReason(m))
			}
		})
	}
	t.Run("nothing names a cluster", func(t *testing.T) {
		w, d := newWorld(), &fakeDriver{}
		w.machine.Labels = nil
		_ = unstructured.SetNestedField(w.owner.Object, "", "spec", "clusterName")
		m, _, err := w.run(t, d, 1)
		if err != nil || len(d.ensured) != 0 || readyReason(m) != "Invalid" {
			t.Errorf("%v, driver asked %d times, %s", err, len(d.ensured), readyReason(m))
		}
	})
}

func TestMachineProblems(t *testing.T) {
	t.Run("invalid parameters wait for a person", func(t *testing.T) {
		m, res, err := newWorld().run(t, &fakeDriver{err: invalidf("cpu is too small")}, 1)
		if err != nil || res.RequeueAfter != 0 || readyReason(m) != "Invalid" {
			t.Errorf("%v %v %s", res, err, readyReason(m))
		}
	})
	t.Run("errors are shown and tried again", func(t *testing.T) {
		m, _, err := newWorld().run(t, &fakeDriver{err: errors.New("no answer")}, 1)
		if err == nil || readyReason(m) != "Error" {
			t.Errorf("%v %s", err, readyReason(m))
		}
	})
	t.Run("a lost node stays provisioned", func(t *testing.T) {
		w := newWorld()
		w.machine.Status.Initialization.Provisioned = ptr.To(true)
		m, _, err := w.run(t, &fakeDriver{state: State{Lost: true, Reason: "WorkloadGone"}}, 1)
		if err != nil || readyReason(m) != "WorkloadGone" || !ptr.Deref(m.Status.Initialization.Provisioned, false) {
			t.Errorf("%v %+v", err, m.Status)
		}
	})
	t.Run("bootstrap data removed after the join", func(t *testing.T) {
		w, d := newWorld(), &fakeDriver{state: State{Provisioned: true}}
		w.machine.Status.Initialization.Provisioned = ptr.To(true)
		w.bootstrap = nil
		if _, _, err := w.run(t, d, 1); err != nil || len(d.ensured) != 1 || d.ensured[0].Bootstrap != nil {
			t.Errorf("%v %+v", err, d.ensured)
		}
	})
}

func TestMachineDeletion(t *testing.T) {
	deleting := func() *world {
		w := newWorld()
		w.machine.DeletionTimestamp, w.machine.Finalizers = ptr.To(metav1.Now()), []string{v1.Finalizer}
		return w
	}
	t.Run("waits for the node", func(t *testing.T) {
		m, res, err := deleting().run(t, &fakeDriver{}, 1)
		if err != nil || m == nil || res.RequeueAfter != deletingInterval || readyReason(m) != "Deleting" {
			t.Errorf("%v %v", res, err)
		}
	})
	t.Run("then goes", func(t *testing.T) {
		w := deleting()
		w.owner, w.bootstrap = nil, nil // both may be gone already
		if m, _, err := w.run(t, &fakeDriver{gone: true}, 1); err != nil || m != nil {
			t.Errorf("%v %+v", err, m)
		}
	})
	t.Run("keeps the machine when the node cannot be removed", func(t *testing.T) {
		if m, _, err := deleting().run(t, &fakeDriver{gone: true, err: errors.New("no answer")}, 1); err == nil || m == nil {
			t.Errorf("%v", err)
		}
	})
}

func TestClusterReport(t *testing.T) {
	obj := &infrav1.CloisterCluster{ObjectMeta: metav1.ObjectMeta{Name: "demo", Namespace: "cloister-demo"}}
	reportCluster(obj)
	if obj.Status.Initialization.Provisioned != nil {
		t.Error("provisioned without an endpoint")
	}
	obj.Spec.ControlPlaneEndpoint = &infrav1.APIEndpoint{Host: "192.0.2.1", Port: 30443}
	c := testClient(t, interceptor.Funcs{}, obj)
	r := &clusterReconciler{Client: c}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(obj)}); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(obj), obj); err != nil || !ptr.Deref(obj.Status.Initialization.Provisioned, false) {
		t.Errorf("%v %+v", err, obj.Status)
	}
}

func TestControlPlaneReport(t *testing.T) {
	tcp := func(phase string, ready int) *unstructured.Unstructured {
		u := object(newObject(kindTenantControlPlane, "cloister-demo", "demo-cp"), `{"status":{"kubernetesResources":{
			"version":{"version":"v1.36.4"},"deployment":{"replicas":2,"updatedReplicas":2,"selector":"a=b"}}}}`)
		_ = unstructured.SetNestedField(u.Object, phase, "status", "kubernetesResources", "version", "status")
		_ = unstructured.SetNestedField(u.Object, int64(ready), "status", "kubernetesResources", "deployment", "readyReplicas")
		return u
	}
	for name, tc := range map[string]struct {
		tcp         *unstructured.Unstructured
		was         bool
		initialized bool
		ready       bool
		message     string
	}{
		"none yet":            {nil, false, false, false, "not got"},
		"starting":            {tcp("Provisioning", 0), false, false, false, "Provisioning"},
		"ready":               {tcp("Ready", 2), false, true, true, "answers"},
		"down after a while":  {tcp("NotReady", 0), true, true, false, "NotReady"},
		"upgrading":           {tcp("Upgrading", 1), true, true, true, "works on it"},
		"unknown, but serves": {tcp("", 1), false, false, false, "nothing yet"},
	} {
		t.Run(name, func(t *testing.T) {
			obj := &infrav1.CloisterControlPlane{ObjectMeta: metav1.ObjectMeta{Name: "demo"}}
			if tc.was {
				obj.Status.Initialization.ControlPlaneInitialized = ptr.To(true)
			}
			reportControlPlane(obj, tc.tcp)
			st := obj.Status
			c := meta.FindStatusCondition(st.Conditions, v1.ConditionReady)
			if !ptr.Deref(st.ExternalManagedControlPlane, false) || ptr.Deref(st.Initialization.ControlPlaneInitialized, false) != tc.initialized ||
				(c.Status == metav1.ConditionTrue) != tc.ready || !strings.Contains(c.Message, tc.message) {
				t.Errorf("got %+v", st)
			}
			if tc.tcp != nil && (*st.Replicas != 2 || st.Version != "v1.36.4" || st.Selector != "a=b") {
				t.Errorf("numbers: %+v", st)
			}
		})
	}
}

func TestWhoWakesWhom(t *testing.T) {
	ctx := context.Background()
	w := newWorld()
	if got := fromMachine(ctx, w.owner); len(got) != 1 || got[0].Name != "m1" {
		t.Errorf("machine: %v", got)
	}
	_ = unstructured.SetNestedField(w.owner.Object, "AWSMachine", "spec", "infrastructureRef", "kind")
	if got := fromMachine(ctx, w.owner); got != nil {
		t.Errorf("another provider's machine: %v", got)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "m1", Namespace: "cloister-demo-nodes", Labels: map[string]string{v1.LabelCluster: "demo", v1.LabelMachine: "m1"}}}
	if got := fromWorkload(ctx, pod); len(got) != 1 || got[0].Namespace != "cloister-demo" {
		t.Errorf("pod: %v", got)
	}
	pod.Namespace = "default"
	if got := fromWorkload(ctx, pod); got != nil {
		t.Errorf("a pod of another namespace with the labels: %v", got)
	}
	// A Cluster wakes its machines, and those that do not say yet whose they are; never another cluster's.
	machine := func(name, cluster string) *infrav1.CloisterMachine {
		m := &infrav1.CloisterMachine{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "cloister-demo"}}
		if cluster != "" {
			m.Labels = map[string]string{capiClusterLabel: cluster}
		}
		return m
	}
	elsewhere := machine("elsewhere", "demo")
	elsewhere.Namespace = "cloister-other"
	c := testClient(t, interceptor.Funcs{}, machine("mine", "demo"), machine("unlabelled", ""), machine("theirs", "other"), elsewhere)
	var woken []string
	for _, req := range (&machineReconciler{Client: c}).fromCluster(ctx, w.cluster) {
		woken = append(woken, req.Name)
	}
	slices.Sort(woken)
	if !slices.Equal(woken, []string{"mine", "unlabelled"}) {
		t.Errorf("cluster: %v", woken)
	}
	tcp := newObject(kindTenantControlPlane, "cloister-demo", "demo-cp")
	tcp.SetLabels(map[string]string{v1.LabelCluster: "demo"})
	if got := fromTenantControlPlane(ctx, tcp); len(got) != 1 || got[0].Name != "demo" {
		t.Errorf("control plane: %v", got)
	}
}
