package core

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Cluster API writes on every Node which Machine it is.
const (
	annotationNodeMachine   = "cluster.x-k8s.io/machine"
	annotationNodeNamespace = "cluster.x-k8s.io/cluster-namespace"
)

// restarting says that etcd and the API server are on their way back.
func (r *clusterRun) restarting() bool {
	rec := r.hc.Status.Etcd.Restore
	return rec != nil && rec.Result == resultRunning && rec.Step == stepStarting
}

// finishRestore brings the nodes in line with the state that came back, once the API server answers again.
func (r *clusterRun) finishRestore(ctx context.Context) error {
	if !r.restarting() {
		return nil
	}
	hosted, err := r.hosted(ctx)
	if errors.Is(err, errNotYet) {
		r.waiting = true
		return nil
	}
	if err != nil {
		return err
	}
	// Page by page, and only the names and what Cluster API wrote on them: the list of a large cluster is not kept.
	var nodes []corev1.Node
	err = eachPage(ctx, hosted, &corev1.NodeList{}, func(page *corev1.NodeList) error {
		for _, n := range page.Items {
			nodes = append(nodes, corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: n.Name, Annotations: map[string]string{
				annotationNodeMachine: n.Annotations[annotationNodeMachine], annotationNodeNamespace: n.Annotations[annotationNodeNamespace],
			}}})
		}
		return nil
	})
	if err != nil {
		r.waiting = true // workInside has put the reason in a condition
		return nil
	}
	machines := newList(gvkMachine)
	if err := r.List(ctx, machines, client.InNamespace(r.cpNS())); err != nil {
		return err
	}
	lost, ghosts := compareNodes(r.cpNS(), machines.Items, nodes)
	for _, n := range ghosts {
		if err := hosted.Delete(ctx, n); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("remove the Node %s, whose machine is gone: %w", n.Name, err)
		}
	}
	for _, m := range lost {
		if err := r.Delete(ctx, m); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("replace the node %s, which the restored cluster does not know: %w", m.GetName(), err)
		}
	}
	rec := r.hc.Status.Etcd.Restore
	rec.Result, rec.Step, rec.CompletedAt = resultSucceeded, "", ptrTo(metav1.Now())
	rec.Message = "The cluster is back at the snapshot " + rec.Snapshot
	if len(lost) > 0 {
		rec.Message += fmt.Sprintf(". %d nodes joined after it and are being replaced", len(lost))
	}
	r.event(corev1.EventTypeNormal, "RestoreCompleted", "Restore", "%s", rec.Message)
	return nil
}

// compareNodes finds the Machines whose node the cluster does not know: a kubelet registers only when it starts, so
// they would never come back. And the Nodes whose Machine is gone. A node that somebody joined by hand has no
// Machine and is left alone.
func compareNodes(namespace string, machines []unstructured.Unstructured, nodes []corev1.Node) (lost []*unstructured.Unstructured, ghosts []*corev1.Node) {
	known, alive := map[string]bool{}, map[string]bool{}
	for _, n := range nodes {
		known[n.Name] = true
	}
	for i := range machines {
		m := &machines[i]
		alive[m.GetName()] = true
		node, _, _ := unstructured.NestedString(m.Object, "status", "nodeRef", "name")
		if node != "" && !known[node] && m.GetDeletionTimestamp() == nil {
			lost = append(lost, m)
		}
	}
	for i := range nodes {
		n := &nodes[i]
		machine := n.Annotations[annotationNodeMachine]
		if machine != "" && n.Annotations[annotationNodeNamespace] == namespace && !alive[machine] {
			ghosts = append(ghosts, n)
		}
	}
	return lost, ghosts
}

// restorePhase is the phase while a restore runs. Empty: none does.
func restorePhase(st v1.HostedClusterStatus, err error) (v1.ClusterPhase, string) {
	rec := st.Etcd.Restore
	if rec == nil || rec.Result != resultRunning {
		return "", ""
	}
	if err != nil {
		return v1.ClusterRestoring, rec.Message + ": " + err.Error()
	}
	return v1.ClusterRestoring, rec.Message
}
