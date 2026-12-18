package infra

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/kalik1/cloister/operator/internal/cloudconfig"
)

func TestPodObjects(t *testing.T) {
	golden(t, "pod", podFor(t, ``))
	golden(t, "pod-volume", podFor(t, `{"cpu":"4","memory":"8Gi","diskSize":"50Gi","storageClassName":"fast","runtimeClassName":"kata","image":"registry.example.org/node:1"}`))
}

func TestNodeImage(t *testing.T) {
	for version, want := range map[string]string{
		"v1.36.4":  "v1.36.4",
		"v1.36.7":  "v1.36.4", // not every patch has an image
		"v1.36.3":  "v1.36.1",
		"v1.36.0":  "v1.36.1", // none is as old
		"v1.37.0":  "v1.37.0",
		"v1.40.2":  "v1.40.2", // newer than this table
		"v1.33.12": "v1.33.12",
	} {
		got, err := nodeImageFor(version)
		if err != nil || got != nodeImage+want {
			t.Errorf("%s: got %s %v", version, got, err)
		}
	}
	for _, bad := range []string{"", "latest", "v1.36", "v1.x.1"} {
		if _, err := nodeImageFor(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestPodScriptsAreValidShell(t *testing.T) {
	for name, s := range map[string]string{"init": podInit, "seed": podSeed} {
		if out, err := exec.Command("bash", "-n", "-c", s).CombinedOutput(); err != nil {
			t.Errorf("%s: %v %s", name, err, out)
		}
	}
	data, err := podBootstrap(testMachine(t, "pod", ""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data["bootstrap.sh"]), "kubeadm join") || len(data["init"]) == 0 || len(data["unit"]) == 0 {
		t.Error("the node pod's Secret is not complete")
	}
	if unit := string(data["unit"]); !strings.Contains(unit, "\n"+cloudconfig.ResetBeforeJoin+"\nExecStart=") {
		t.Errorf("a join that failed halfway would stop every later one:\n%s", unit)
	}
}

// CRI-O gives a container a writable cgroup tree only when its command contains /sbin/init.
func TestNodeCommandIsRecognisedAsSystemd(t *testing.T) {
	if cmd := podFor(t, "").Spec.Containers[0].Command[0]; !strings.Contains(cmd, "/sbin/init") {
		t.Errorf("the command is %s", cmd)
	}
}

func TestPodParameters(t *testing.T) {
	for in, want := range map[string]string{
		``: "", `{"cpu":"100m"}`: "at least 500m", `{"memory":"1"}`: "at least 1Gi", `{"diskSize":"x"}`: "not a quantity", `[]`: "cannot be read",
	} {
		_, err := parsePodParameters([]byte(in))
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", in, err, want)
		}
	}
}

func TestPodState(t *testing.T) {
	waiting := func(reason, message, last string) []corev1.ContainerStatus {
		cs := corev1.ContainerStatus{Name: "node", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: message}}}
		if last != "" {
			cs.LastTerminationState.Terminated = &corev1.ContainerStateTerminated{Message: last}
		}
		return []corev1.ContainerStatus{cs}
	}
	for name, tc := range map[string]struct {
		status      corev1.PodStatus
		keeps       bool
		provisioned bool
		lost        bool
		message     string
	}{
		"running":      {corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "10.0.0.9"}}}, false, true, false, "runs on host1"},
		"no address":   {corev1.PodStatus{Phase: corev1.PodRunning}, false, false, false, "no address"},
		"crash":        {corev1.PodStatus{Phase: corev1.PodRunning, PodIPs: []corev1.PodIP{{IP: "10.0.0.9"}}, ContainerStatuses: waiting("CrashLoopBackOff", "back-off", "cloister: the cgroups are read-only")}, false, false, false, "cgroups are read-only"},
		"pull":         {corev1.PodStatus{Phase: corev1.PodPending, InitContainerStatuses: waiting("ImagePullBackOff", "no such tag", "")}, false, false, false, "no such tag"},
		"no host":      {corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Message: "Insufficient cpu"}}}, false, false, false, "Insufficient cpu"},
		"starting":     {corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: waiting("ContainerCreating", "", "")}, false, false, false, "is starting"},
		"evicted":      {corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted"}, false, false, true, "Its disk is gone"},
		"evicted, pvc": {corev1.PodStatus{Phase: corev1.PodFailed, Reason: "Evicted"}, true, false, false, "takes over its disk"},
	} {
		t.Run(name, func(t *testing.T) {
			st := podState(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "n"}, Spec: corev1.PodSpec{NodeName: "host1"}, Status: tc.status}, tc.keeps)
			if st.Provisioned != tc.provisioned || st.Lost != tc.lost || st.Failed || !strings.Contains(st.Message, tc.message) {
				t.Errorf("got %+v", st)
			}
		})
	}
}

// secretsWithUID gives Secrets a UID, as an API server does and the fake client does not.
var secretsWithUID = interceptor.Funcs{Apply: func(ctx context.Context, w client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
	if err := w.Apply(ctx, obj, opts...); err != nil {
		return err
	}
	if u, ok := obj.(interface {
		GetKind() string
		GetName() string
		SetUID(types.UID)
	}); ok && u.GetKind() == "Secret" {
		u.SetUID("uid-of-" + types.UID(u.GetName()))
	}
	return nil
}}

// An evicted pod is deleted through the API: no failed pod is left to look at.
func TestDeletedNodePod(t *testing.T) {
	for name, tc := range map[string]struct {
		parameters  string
		provisioned bool
		lost        bool
	}{
		"its volume is still there": {`{"storageClassName":"fast"}`, true, false},
		"its emptyDir is gone":      {``, true, true},
		"it was not a node yet":     {``, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			c := testClient(t, secretsWithUID)
			d := NewPodDriver(c, c)
			m := testMachine(t, "pod", tc.parameters)
			key := client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}
			if _, err := d.Ensure(ctx, m); err != nil {
				t.Fatal(err)
			}
			if err := c.Delete(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name}}); err != nil {
				t.Fatal(err)
			}
			m.Object.Status.Initialization.Provisioned = ptr.To(tc.provisioned)
			st, err := d.Ensure(ctx, m)
			if err != nil || st.Lost != tc.lost {
				t.Fatalf("%+v %v", st, err)
			}
			if err := c.Get(ctx, key, &corev1.Pod{}); (err == nil) == tc.lost {
				t.Errorf("lost: %v, the pod: %v", tc.lost, err)
			}
		})
	}
}

// Cluster API's bootstrap Secret may be gone when a node that joined long ago loses its pod. The node's own copy is
// enough to start it again; without that copy only a new machine helps.
func TestPodComesBackWithoutNewBootstrapData(t *testing.T) {
	for name, tc := range map[string]struct {
		copyGone bool
		lost     bool
	}{
		"the node's copy is there": {false, false},
		"the copy is gone too":     {true, true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			c := testClient(t, secretsWithUID)
			d := NewPodDriver(c, c)
			m := testMachine(t, "pod", `{"storageClassName":"fast"}`)
			key := client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}
			if _, err := d.Ensure(ctx, m); err != nil {
				t.Fatal(err)
			}
			copyKey := client.ObjectKey{Namespace: m.NodesNamespace, Name: secretName(m)}
			before := &corev1.Secret{}
			if err := c.Get(ctx, copyKey, before); err != nil {
				t.Fatal(err)
			}
			// The fake API server stores no UID; a real one made it long ago.
			before.UID = "uid-from-the-first-day"
			if err := c.Update(ctx, before); err != nil {
				t.Fatal(err)
			}
			// The node joined, its pod was evicted and removed, and the controller comes without bootstrap data.
			if err := c.Delete(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name}}); err != nil {
				t.Fatal(err)
			}
			if tc.copyGone {
				if err := c.Delete(ctx, before); err != nil {
					t.Fatal(err)
				}
			}
			m.Object.Status.Initialization.Provisioned = ptr.To(true)
			m.Bootstrap, m.BootstrapRaw = nil, nil
			st, err := d.Ensure(ctx, m)
			if err != nil || st.Lost != tc.lost || st.Failed {
				t.Fatalf("%+v %v", st, err)
			}
			pod := &corev1.Pod{}
			err = c.Get(ctx, key, pod)
			if tc.lost {
				if err == nil || st.Reason != "BootstrapDataGone" {
					t.Errorf("a pod without its Secret was made, or the reason is wrong: %+v %v", st, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("no new pod: %v", err)
			}
			if owner := metav1.GetControllerOf(pod); owner == nil || owner.Kind != "Secret" || owner.Name != before.Name || owner.UID != before.UID {
				t.Errorf("the pod's controller is %+v", owner)
			}
			after := &corev1.Secret{}
			if err := c.Get(ctx, copyKey, after); err != nil || !reflect.DeepEqual(after.Data, before.Data) {
				t.Errorf("the node's copy changed: %v", err)
			}
		})
	}
	t.Run("a machine that never ran needs its data", func(t *testing.T) {
		c := testClient(t, secretsWithUID)
		m := testMachine(t, "pod", "")
		m.Bootstrap = nil
		_, err := NewPodDriver(c, c).Ensure(context.Background(), m)
		var invalid *invalidError
		if !errors.As(err, &invalid) {
			t.Errorf("got %v", err)
		}
	})
}

func TestPodDriverLifecycle(t *testing.T) {
	ctx := context.Background()
	c := testClient(t, secretsWithUID)
	d := NewPodDriver(c, c)
	m := testMachine(t, "pod", `{"storageClassName":"fast"}`)
	key := client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}
	if st, err := d.Ensure(ctx, m); err != nil || st.Failed || st.Lost || st.Workload != "Pod/cloister-demo-nodes/"+m.Name {
		t.Fatalf("%+v %v", st, err)
	}
	pod := &corev1.Pod{}
	if err := c.Get(ctx, key, pod); err != nil {
		t.Fatal(err)
	}
	if got := escapes(pod); len(got) > 0 {
		t.Errorf("the pod in the cluster can get out: %v", got)
	}
	// What kubectl drain and k4all look at: is there a controller that cares for the pod?
	owner := metav1.GetControllerOf(pod)
	if owner == nil || owner.Kind != "Secret" || owner.Name != secretName(m) || owner.UID != "uid-of-"+types.UID(secretName(m)) {
		t.Errorf("the pod's controller is %+v", owner)
	}
	pvc := &corev1.PersistentVolumeClaim{}
	if err := c.Get(ctx, key, pvc); err != nil {
		t.Fatal(err)
	}
	if len(pvc.OwnerReferences) != 0 {
		t.Error("the node's disk would go when somebody deletes the Secret")
	}

	// Evicted with a volume: the pod goes, and a new one comes back on the same disk.
	pod.Status.Phase = corev1.PodFailed
	if err := c.Status().Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	m.Object.Status.Initialization.Provisioned = ptr.To(true)
	for range 2 {
		if st, err := d.Ensure(ctx, m); err != nil || st.Failed || st.Lost {
			t.Fatalf("%+v %v", st, err)
		}
	}
	if err := c.Get(ctx, key, pod); err != nil || pod.Status.Phase == corev1.PodFailed {
		t.Errorf("no new pod: %v", err)
	}

	for i, want := range []bool{false, true} {
		if done, err := d.Delete(ctx, m); err != nil || done != want {
			t.Errorf("delete %d: %v %v", i+1, done, err)
		}
	}
	m.Parameters = nil
	if st, err := d.Ensure(ctx, m); err != nil || !st.Lost {
		t.Errorf("a node that lost its emptyDir must be replaced: %+v %v", st, err)
	}
}

// An API server without user namespaces drops hostUsers and takes the rest: nothing may be made then.
func TestNoPodWithoutUserNamespaces(t *testing.T) {
	ctx := context.Background()
	c := testClient(t, interceptor.Funcs{Apply: func(ctx context.Context, w client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
		if u, ok := obj.(interface{ GetKind() string }); ok && u.GetKind() == "Pod" {
			o := &client.ApplyOptions{}
			o.ApplyOptions(opts)
			if len(o.DryRun) == 0 {
				t.Error("the pod was made")
			}
			unstructured.RemoveNestedField(obj.(interface{ UnstructuredContent() map[string]any }).UnstructuredContent(), "spec", "hostUsers")
			return nil
		}
		return w.Apply(ctx, obj, opts...)
	}})
	st, err := NewPodDriver(c, c).Ensure(ctx, testMachine(t, "pod", ""))
	if err != nil || !st.Failed || st.Lost || st.Reason != "NoUserNamespaces" {
		t.Errorf("%+v %v", st, err)
	}
}
