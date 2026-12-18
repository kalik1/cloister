package core

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func (r *poolRun) machines(ctx context.Context) ([]unstructured.Unstructured, error) {
	l := newList(gvkMachine)
	err := r.List(ctx, l, client.InNamespace(r.pool.Namespace), client.MatchingLabels{v1.LabelCluster: r.pool.Spec.ClusterName, v1.LabelPool: r.pool.Name})
	if absent(err) {
		return nil, nil
	}
	return l.Items, err
}

// observe fills the status in from the Machines, not from the MachineDeployment: its numbers come a moment later.
func (r *poolRun) observe(ctx context.Context) error {
	machines, err := r.machines(ctx)
	if err != nil {
		return err
	}
	st := &r.pool.Status
	st.Selector = labels.Set{v1.LabelCluster: r.pool.Spec.ClusterName, v1.LabelPool: r.pool.Name}.String()
	st.Replicas, st.ReadyReplicas, st.UpToDateReplicas, st.Machines = int32(len(machines)), 0, 0, nil
	newest := ""
	for i := range machines {
		m := machineStatus(&machines[i])
		if m.Workload, err = r.workload(ctx, &machines[i], &m); err != nil {
			return err
		}
		if m.Ready {
			st.ReadyReplicas++
		}
		if m.UpToDate {
			st.UpToDateReplicas++
			newest = m.Version
		}
		st.Machines = append(st.Machines, m)
	}
	slices.SortFunc(st.Machines, func(a, b v1.MachineStatus) int { return strings.Compare(a.Name, b.Name) })
	st.Version = firstOf(newest, st.Version)
	return nil
}

// machineStatus is a Machine in the pool's status.
func machineStatus(m *unstructured.Unstructured) v1.MachineStatus {
	_, addrs := machineNode(m)
	phase, _, _ := unstructured.NestedString(m.Object, "status", "phase")
	node, _, _ := unstructured.NestedString(m.Object, "status", "nodeRef", "name")
	version, _, _ := unstructured.NestedString(m.Object, "status", "nodeInfo", "kubeletVersion")
	if version == "" {
		version, _, _ = unstructured.NestedString(m.Object, "spec", "version")
	}
	created := m.GetCreationTimestamp()
	slices.Sort(addrs)
	out := v1.MachineStatus{
		Name: m.GetName(), Phase: phase, NodeName: node, Version: version, Addresses: slices.Compact(addrs), CreatedAt: &created,
		Ready:    machineCondition(m, "Ready").Status == metav1.ConditionTrue && m.GetDeletionTimestamp() == nil,
		UpToDate: machineCondition(m, "UpToDate").Status != metav1.ConditionFalse && m.GetDeletionTimestamp() == nil,
	}
	for _, kind := range []string{"Deleting", "InfrastructureReady", "BootstrapConfigReady", "NodeHealthy"} {
		c := machineCondition(m, kind)
		wrong := c.Status == metav1.ConditionFalse || c.Status == metav1.ConditionUnknown
		if kind == "Deleting" {
			wrong = c.Status == metav1.ConditionTrue
		}
		if wrong && c.Message != "" {
			out.Message = plainMachineMessage(strings.TrimPrefix(c.Message, "* "))
			break
		}
	}
	return out
}

// plainMachineMessage says in plain words what Cluster API says with the names of its own fields, where people
// meet it every time a node starts.
func plainMachineMessage(text string) string {
	if strings.HasPrefix(text, "Waiting for a Node with spec.providerID") {
		return "It has not joined the cluster yet"
	}
	return text
}

func machineCondition(m *unstructured.Unstructured, kind string) metav1.Condition {
	list, _, _ := unstructured.NestedSlice(m.Object, "status", "conditions")
	for _, item := range list {
		c, _ := item.(map[string]any)
		if c["type"] == kind {
			status, _ := c["status"].(string)
			reason, _ := c["reason"].(string)
			message, _ := c["message"].(string)
			return metav1.Condition{Type: kind, Status: metav1.ConditionStatus(status), Reason: reason, Message: message}
		}
	}
	return metav1.Condition{}
}

// workload tells what runs the machine here, and takes the driver's own words for what is wrong.
func (r *poolRun) workload(ctx context.Context, m *unstructured.Unstructured, st *v1.MachineStatus) (string, error) {
	ref, _, _ := unstructured.NestedStringMap(m.Object, "spec", "infrastructureRef")
	if ref["kind"] != "CloisterMachine" {
		return "", nil
	}
	cm := &infrav1.CloisterMachine{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: m.GetNamespace(), Name: ref["name"]}, cm); err != nil {
		return "", client.IgnoreNotFound(err)
	}
	if c := meta.FindStatusCondition(cm.Status.Conditions, "Ready"); c != nil && c.Status == metav1.ConditionFalse && c.Message != "" && st.Phase != "Running" {
		st.Message = c.Message
	}
	return cm.Status.Workload, nil
}

func conditionText(list []metav1.Condition, kind, none string) string {
	if c := meta.FindStatusCondition(list, kind); c != nil && c.Message != "" {
		return c.Message
	}
	return none
}

// finishStatus derives phase, message and conditions. The Event of a new phase waits until the status is stored.
func (r *poolRun) finishStatus(before *v1.NodePool, err error) {
	p := r.pool
	p.Status.ObservedGeneration = p.Generation
	phase, message := poolPhase(p, r.hc, before.Status.Phase, err)
	p.Status.Phase, p.Status.Message = phase, message
	setCondition(&p.Status.Conditions, p.Generation, v1.ConditionReady, phase == v1.PoolReady, string(phase), message)
	if before.Status.Phase == phase {
		return
	}
	kind := corev1.EventTypeNormal
	if phase == v1.PoolBlocked || phase == v1.PoolDegraded {
		kind = corev1.EventTypeWarning
	}
	r.phaseEvent = func() { r.event(kind, "Phase"+string(phase), "Reconcile", "Pool %s: %s", p.Name, message) }
}

// poolPhase puts the pool's state in one word and one sentence.
func poolPhase(p *v1.NodePool, hc *v1.HostedCluster, was v1.PoolPhase, err error) (v1.PoolPhase, string) {
	st, want := p.Status, wantedReplicas(p)
	switch {
	case isSpecError(err):
		return v1.PoolBlocked, err.Error()
	case errors.Is(err, errNotYet):
		return v1.PoolPending, "Waits for the control plane"
	case err != nil:
		return v1.PoolDegraded, err.Error()
	case p.Spec.Paused:
		return v1.PoolPaused, "Paused: Cloister changes nothing in this pool"
	case hc != nil && hc.Spec.Paused:
		return v1.PoolPaused, "The cluster is paused"
	}
	trouble := ""
	for _, m := range st.Machines {
		if m.Phase == "Failed" {
			return v1.PoolDegraded, fmt.Sprintf("%s failed: %s", m.Name, firstOf(m.Message, "Cluster API gives no reason"))
		}
		if !m.Ready && trouble == "" && m.Message != "" {
			trouble = fmt.Sprintf(". %s: %s", m.Name, m.Message)
		}
	}
	progress := readyText(st.ReadyReplicas, want, "node", "nodes")
	switch {
	case st.UpToDateReplicas < st.Replicas:
		return v1.PoolUpdating, fmt.Sprintf("Replacing nodes: %d of %d are up to date%s", st.UpToDateReplicas, want, trouble)
	case st.Replicas == want && st.ReadyReplicas == want:
		return v1.PoolReady, progress
	case st.Replicas == want && (was == v1.PoolReady || was == v1.PoolDegraded):
		return v1.PoolDegraded, progress + trouble
	}
	return v1.PoolScaling, progress + trouble
}

// existingPublished reads the endpoint back from the cluster's status.
func existingPublished(hc *v1.HostedCluster) (*endpoint, error) {
	u, err := url.Parse(hc.Status.Endpoint)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseInt(u.Port(), 10, 32)
	if err != nil {
		return nil, fmt.Errorf("the cluster's endpoint %q has no port", hc.Status.Endpoint)
	}
	return &endpoint{Type: hc.Spec.Endpoint.Type, Address: u.Hostname(), Port: int32(port)}, nil
}
