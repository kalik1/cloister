package infra

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// lostWorld is a machine whose node is an hour old and belongs to a MachineSet.
func lostWorld() *world {
	w := newWorld()
	w.owner.SetUID("u1")
	w.owner.SetCreationTimestamp(metav1.NewTime(time.Now().Add(-time.Hour)))
	w.owner.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "cluster.x-k8s.io/v1beta2", Kind: "MachineSet", Name: "workers-abc12", UID: "s1", Controller: ptr.To(true)}})
	w.machine.Status.Initialization.Provisioned = ptr.To(true)
	return w
}

func TestLostNodeIsReplaced(t *testing.T) {
	lost := State{Lost: true, Reason: "WorkloadGone", Message: "The node pod was deleted, and its disk with it"}
	for name, tc := range map[string]struct {
		change  func(*world)
		state   State
		deleted bool
		message string
	}{
		"replaced":          {func(*world) {}, lost, true, "is being replaced"},
		"not by waiting":    {func(*world) {}, State{Failed: true, Reason: "NoUserNamespaces", Message: "Use virtual machines"}, false, "Use virtual machines"},
		"not while it runs": {func(*world) {}, State{Provisioned: true}, false, ""},
		"nobody makes another one": {func(w *world) { w.owner.SetOwnerReferences(nil) }, lost, false,
			"No MachineSet owns its Machine"},
		"a set of another project": {func(w *world) {
			refs := w.owner.GetOwnerReferences()
			refs[0].APIVersion = "example.org/v1"
			w.owner.SetOwnerReferences(refs)
		}, lost, false, "No MachineSet owns its Machine"},
		"too young": {func(w *world) { w.owner.SetCreationTimestamp(metav1.Now()) }, lost, false, "is being replaced"},
		"already going": {func(w *world) {
			w.owner.SetDeletionTimestamp(ptr.To(metav1.Now()))
			w.owner.SetFinalizers([]string{"machine.cluster.x-k8s.io"})
		}, lost, false, "is being replaced"},
		"paused": {func(w *world) { w.cluster.Object["spec"] = map[string]any{"paused": true} }, lost, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := lostWorld()
			tc.change(w)
			deleted := 0
			c := testClient(t, interceptor.Funcs{Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				deleted++
				o := (&client.DeleteOptions{}).ApplyOptions(opts)
				if o.Preconditions == nil || ptr.Deref(o.Preconditions.UID, "") != "u1" {
					t.Error("a Machine that came back with the same name could be deleted")
				}
				now := newObject(kindMachine, "", "")
				if err := c.Get(ctx, client.ObjectKeyFromObject(obj), now); err != nil {
					t.Fatal(err)
				}
				for _, a := range skipGoodbye {
					if _, ok := now.GetAnnotations()[a]; !ok {
						t.Errorf("Cluster API would wait for a dead node: no %s", a)
					}
				}
				return c.Delete(ctx, obj, opts...)
			}}, w.machine, w.owner, w.cluster, w.bootstrap)
			m, res, err := reconcileOnce(t, c, w, tc.state)
			if err != nil || (deleted > 0) != tc.deleted {
				t.Fatalf("deleted %d times, %v", deleted, err)
			}
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(w.owner), newObject(kindMachine, "", "")); apierrors.IsNotFound(err) != tc.deleted {
				t.Errorf("the Machine: %v", err)
			}
			if cond := meta.FindStatusCondition(m.Status.Conditions, v1.ConditionReady); tc.message != "" && (cond == nil || cond.Reason != tc.state.Reason || !strings.Contains(cond.Message, tc.message)) {
				t.Errorf("shown: %+v", cond)
			}
			if tc.message != "" && (res.RequeueAfter <= 0 || res.RequeueAfter > settledInterval) {
				t.Errorf("looked at again after %v", res.RequeueAfter)
			}
		})
	}
}

// A refusal must be seen and tried again: without the new machine the pool stays a node short.
func TestReplacementErrors(t *testing.T) {
	no := errors.New("no")
	for name, funcs := range map[string]interceptor.Funcs{
		"delete": {Delete: func(context.Context, client.WithWatch, client.Object, ...client.DeleteOption) error { return no }},
		"patch": {Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, p client.Patch, opts ...client.PatchOption) error {
			if obj.GetName() == "machine-1" {
				return no
			}
			return c.Patch(ctx, obj, p, opts...)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := lostWorld()
			c := testClient(t, funcs, w.machine, w.owner, w.cluster, w.bootstrap)
			if _, _, err := reconcileOnce(t, c, w, State{Lost: true, Reason: "Ended"}); !errors.Is(err, no) {
				t.Errorf("got %v", err)
			}
		})
	}
}

func reconcileOnce(t *testing.T, c client.WithWatch, w *world, st State) (*infrav1.CloisterMachine, ctrl.Result, error) {
	t.Helper()
	r := &machineReconciler{Client: c, live: c, drivers: map[string]Driver{"pod": &fakeDriver{state: st}}}
	key := client.ObjectKeyFromObject(w.machine)
	res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key})
	m := &infrav1.CloisterMachine{}
	if gerr := c.Get(context.Background(), key, m); gerr != nil {
		t.Fatal(gerr)
	}
	return m, res, err
}
