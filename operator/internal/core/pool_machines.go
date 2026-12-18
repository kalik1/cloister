package core

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// annotationDeleteMachine makes Cluster API take this Machine first when the pool gets smaller.
const annotationDeleteMachine = "cluster.x-k8s.io/delete-machine"

// machineRequests answers the annotations that ask for one node to be replaced or removed. Each is answered once and
// taken away, also when the answer is no: an Event says what happened.
func (r *poolRun) machineRequests(ctx context.Context) error {
	if name := r.pool.Annotations[v1.AnnotationReplaceMachine]; name != "" {
		if err := r.replaceMachine(ctx, name); err != nil {
			return fmt.Errorf("replace the node %s: %w", name, err)
		}
	}
	if name := r.pool.Annotations[v1.AnnotationRemoveMachine]; name != "" {
		if err := r.removeMachine(ctx, name); err != nil {
			return fmt.Errorf("remove the node %s: %w", name, err)
		}
	}
	return nil
}

// replaceMachine deletes the Machine. The MachineDeployment makes another one.
func (r *poolRun) replaceMachine(ctx context.Context, name string) error {
	m, refusal, err := r.ownMachine(ctx, name)
	if err != nil {
		return err
	}
	if refusal != "" {
		return r.refuse(ctx, v1.AnnotationReplaceMachine, "ReplaceRefused", refusal)
	}
	if err := r.Delete(ctx, m); client.IgnoreNotFound(err) != nil {
		return err
	}
	r.event(corev1.EventTypeNormal, "NodeReplaced", "Replace", "Replacing the node %s of pool %s", name, r.pool.Name)
	return r.answer(ctx, v1.AnnotationReplaceMachine, nil)
}

// removeMachine marks the Machine as the next to go, and makes the pool one smaller.
func (r *poolRun) removeMachine(ctx context.Context, name string) error {
	m, refusal, err := r.ownMachine(ctx, name)
	if err != nil {
		return err
	}
	auto := r.pool.Spec.Autoscaling
	count := wantedReplicas(r.pool)
	if auto != nil && r.md != nil {
		count = int32(nestedInt(r.md.Object, "spec", "replicas"))
	}
	switch {
	case refusal != "":
	case auto != nil && r.md == nil:
		// With autoscaling the number of nodes is the MachineDeployment's. Without it there is nothing to make smaller,
		// and the Machine must not be marked for a removal that does not come.
		refusal = "the pool's MachineDeployment is not there: it is made again in a moment, ask then"
	case auto != nil && count <= auto.Min:
		refusal = fmt.Sprintf("the pool has %d nodes, and autoscaling.min keeps %d", count, auto.Min)
	case count < 1:
		refusal = "the pool has no nodes"
	}
	if refusal != "" {
		return r.refuse(ctx, v1.AnnotationRemoveMachine, "RemoveRefused", refusal)
	}
	old := m.DeepCopy()
	marks := m.GetAnnotations()
	if marks == nil {
		marks = map[string]string{}
	}
	marks[annotationDeleteMachine] = time.Now().UTC().Format(time.RFC3339)
	m.SetAnnotations(marks)
	if err := r.Patch(ctx, m, client.MergeFrom(old)); err != nil {
		return err
	}
	smaller := count - 1
	if auto == nil {
		// One write for both: the pool cannot get smaller twice for one request.
		err = r.answer(ctx, v1.AnnotationRemoveMachine, &smaller)
	} else if err = r.answer(ctx, v1.AnnotationRemoveMachine, nil); err == nil {
		// The number is the MachineDeployment's here. The annotation goes first: a request that gets lost can be made
		// again, one that counts twice takes a node nobody wanted to lose.
		err = r.shrinkDeployment(ctx, smaller)
	}
	if err != nil {
		return err
	}
	r.event(corev1.EventTypeNormal, "NodeRemoved", "Remove", "Removing the node %s: the pool %s goes from %d to %d nodes", name, r.pool.Name, count, smaller)
	return nil
}

func (r *poolRun) shrinkDeployment(ctx context.Context, to int32) error {
	old := r.md.DeepCopy()
	if err := unstructured.SetNestedField(r.md.Object, int64(to), "spec", "replicas"); err != nil {
		return err
	}
	return r.Patch(ctx, r.md, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{}))
}

// ownMachine finds the Machine, and refuses one that is not of this pool: the annotation's writer has rights on this
// pool only.
func (r *poolRun) ownMachine(ctx context.Context, name string) (m *unstructured.Unstructured, refusal string, err error) {
	if r.pool.Spec.Paused || r.hc.Spec.Paused {
		return nil, "the pool is paused", nil
	}
	m = newObject(gvkMachine, r.pool.Namespace, name)
	if err := r.Get(ctx, client.ObjectKeyFromObject(m), m); err != nil {
		if absent(err) {
			return nil, fmt.Sprintf("the pool %s has no node %s", r.pool.Name, name), nil
		}
		return nil, "", err
	}
	l := m.GetLabels()
	if l[v1.LabelCluster] != r.pool.Spec.ClusterName || l[v1.LabelPool] != r.pool.Name {
		return nil, fmt.Sprintf("the pool %s has no node %s", r.pool.Name, name), nil
	}
	if m.GetDeletionTimestamp() != nil {
		return nil, fmt.Sprintf("the node %s is already on its way out", name), nil
	}
	return m, "", nil
}

func (r *poolRun) refuse(ctx context.Context, annotation, reason, why string) error {
	r.event(corev1.EventTypeWarning, reason, "Request", "Not done: %s", why)
	return r.answer(ctx, annotation, nil)
}

// answer takes the annotation away, and writes the new number of nodes with it when there is one.
func (r *poolRun) answer(ctx context.Context, annotation string, replicas *int32) error {
	old := r.pool.DeepCopy()
	delete(r.pool.Annotations, annotation)
	if replicas != nil {
		r.pool.Spec.Replicas = replicas
	}
	return r.Patch(ctx, r.pool, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{}))
}
