package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/infra"
)

// maxVersionHistory is how many versions the status remembers.
const maxVersionHistory = 10

// condition sets a condition of the cluster.
func (r *clusterRun) condition(kind string, ok bool, reason, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	was := meta.FindStatusCondition(r.hc.Status.Conditions, kind)
	setCondition(&r.hc.Status.Conditions, r.hc.Generation, kind, ok, reason, message)
	if !slices.Contains(milestones, kind) || was != nil && (was.Status == metav1.ConditionTrue) == ok {
		return
	}
	switch {
	case ok:
		r.event(corev1.EventTypeNormal, kind, "Reconcile", "%s", message)
	case was != nil:
		r.event(corev1.EventTypeWarning, strings.TrimSuffix(kind, "Ready")+"NotReady", "Reconcile", "%s", message)
	}
}

// milestones are the conditions whose change is worth an Event.
var milestones = []string{v1.ConditionEngineReady, v1.ConditionEtcdReady, v1.ConditionControlPlaneReady, v1.ConditionEndpointReady, v1.ConditionIsolated, v1.ConditionAddonsReady}

func setCondition(list *[]metav1.Condition, generation int64, kind string, ok bool, reason, message string) {
	status := metav1.ConditionFalse
	if ok {
		status = metav1.ConditionTrue
	}
	meta.SetStatusCondition(list, metav1.Condition{Type: kind, Status: status, Reason: reason, Message: message, ObservedGeneration: generation})
}

// isolationCondition promises isolation only when something enforces the policies.
func (r *clusterRun) isolationCondition() {
	weakest := v1.IsolationLevel("")
	for _, p := range r.pools {
		weakest = weaker(weakest, poolLevel(p.Spec.Provider))
	}
	r.hc.Status.Isolation = weakest
	engine := r.platform().NetworkPolicyEngine
	switch {
	case engine == "":
		r.condition(v1.ConditionIsolated, false, "NoPolicyEngine", "No network plugin that enforces network policies was found: the nodes can reach this cluster's network. Install Calico or Cilium")
	case r.hc.Spec.Isolation.NetworkPolicies != nil && !*r.hc.Spec.Isolation.NetworkPolicies:
		r.condition(v1.ConditionIsolated, false, "TurnedOff", "isolation.networkPolicies is off: the nodes can reach this cluster's network")
	case len(otherNetworks(r.hc, r.pools)) > 0:
		// The cluster allowed it, so it is no fault. But "isolated" would promise what no policy can keep there.
		r.condition(v1.ConditionIsolated, false, "OtherNetwork", "Network policies do not hold on the networks this cluster allows its nodes: %s. What these nodes reach is decided by the network itself. %s keeps the other nodes from this cluster's networks",
			strings.Join(otherNetworks(r.hc, r.pools), ", "), engine)
	default:
		r.condition(v1.ConditionIsolated, true, "Enforced", "%s keeps the nodes from this cluster's networks: %s", engine, strings.Join(r.platform().ManagementCIDRs, ", "))
	}
}

// otherNetworks are the pools whose nodes are on a network of their own, as "pool x on namespace/name". A pool with
// a network that is not allowed has no such node, unless it has some from the time when it was.
func otherNetworks(hc *v1.HostedCluster, pools []v1.NodePool) []string {
	var out []string
	for _, p := range pools {
		if p.Spec.Provider != v1.ProviderVM || p.Spec.Parameters == nil {
			continue
		}
		var params struct {
			Network string `json:"network"`
		}
		if err := json.Unmarshal(p.Spec.Parameters.Raw, &params); err != nil || params.Network == "" {
			continue
		}
		full, err := infra.CheckNetwork(hc, params.Network)
		if err != nil {
			if p.Status.Replicas == 0 {
				continue
			}
			full = params.Network
		}
		out = append(out, "pool "+p.Name+" on "+full)
	}
	slices.Sort(out)
	return out
}

func poolLevel(provider string) v1.IsolationLevel {
	switch provider {
	case v1.ProviderPod:
		return v1.IsolationSharedKernel
	case v1.ProviderVM:
		return v1.IsolationVM
	case v1.ProviderMetal:
		return v1.IsolationMachine
	}
	return v1.IsolationExternal
}

// weaker is the level that separates less.
func weaker(a, b v1.IsolationLevel) v1.IsolationLevel {
	order := []v1.IsolationLevel{v1.IsolationSharedKernel, v1.IsolationVM, v1.IsolationMachine, v1.IsolationExternal}
	if a == "" || slices.Index(order, b) < slices.Index(order, a) {
		return b
	}
	return a
}

// recordVersion follows the control plane from one version to the next.
func (r *clusterRun) recordVersion() {
	st, now := &r.hc.Status, metav1.Now()
	want := r.version()
	if len(st.VersionHistory) == 0 || st.VersionHistory[0].Version != want {
		st.VersionHistory = append([]v1.VersionRecord{{Version: want, StartedAt: &now}}, st.VersionHistory...)
		if len(st.VersionHistory) > maxVersionHistory {
			st.VersionHistory = st.VersionHistory[:maxVersionHistory]
		}
		if st.Version != "" {
			r.event(corev1.EventTypeNormal, "UpgradeStarted", "Upgrade", "The control plane moves from %s to %s", st.Version, want)
		}
	}
	if r.cp.Ready && r.cp.Version == want && st.Version != want {
		if st.Version != "" {
			r.event(corev1.EventTypeNormal, "UpgradeCompleted", "Upgrade", "The control plane runs %s", want)
		}
		st.Version = want
		st.VersionHistory[0].CompletedAt = &now
	}
}

// controlPlaneConditions reports the API server and its endpoint. It says whether the API server can be used.
func (r *clusterRun) controlPlaneConditions(endpointErr error) bool {
	st := &r.hc.Status
	st.ControlPlane = v1.ReplicaStatus{Desired: r.hc.Spec.ControlPlane.Replicas, Ready: r.cp.Replicas}
	st.Endpoint = r.endpoint.URL()
	switch {
	case endpointErr != nil:
		r.condition(v1.ConditionEndpointReady, false, "CannotChange", "%s", endpointErr)
	case r.endpoint.Address == "" && r.endpoint.Type == v1.EndpointLoadBalancer:
		r.condition(v1.ConditionEndpointReady, false, "NoAddress", "The load balancer has not given an address yet. Check that it has free ones")
	case r.endpoint.Address == "":
		r.condition(v1.ConditionEndpointReady, false, "Waiting", "The control plane has no address yet")
	default:
		r.condition(v1.ConditionEndpointReady, true, "Published", "The API server is published at %s", st.Endpoint)
	}
	if !r.cp.Ready {
		r.condition(v1.ConditionControlPlaneReady, false, firstOf(r.cp.Phase, "Provisioning"), "%s", readyText(r.cp.Replicas, r.hc.Spec.ControlPlane.Replicas, "control plane replica", "control plane replicas"))
		return false
	}
	r.condition(v1.ConditionControlPlaneReady, true, "Ready", "%s", readyText(r.cp.Replicas, r.hc.Spec.ControlPlane.Replicas, "control plane replica", "control plane replicas"))
	return r.endpoint.Address != ""
}

// nodesCondition adds up the pools.
func (r *clusterRun) nodesCondition() {
	st := &r.hc.Status
	st.Pools, st.Nodes = int32(len(r.pools)), v1.ReplicaStatus{}
	var bad []string
	for _, p := range r.pools {
		if p.Spec.Replicas != nil {
			st.Nodes.Desired += *p.Spec.Replicas
		}
		st.Nodes.Ready += p.Status.ReadyReplicas
		if p.Status.Phase != v1.PoolReady && p.Status.Phase != v1.PoolPaused {
			bad = append(bad, p.Name)
		}
	}
	switch {
	case len(r.pools) == 0:
		r.condition(v1.ConditionNodesReady, true, "NoPools", "The cluster has no node pool yet")
	case len(bad) > 0:
		slices.Sort(bad)
		r.condition(v1.ConditionNodesReady, false, "PoolsNotReady", "%s. Not settled: %s", readyText(st.Nodes.Ready, st.Nodes.Desired, "node", "nodes"), strings.Join(bad, ", "))
	default:
		r.condition(v1.ConditionNodesReady, true, "Ready", "%s", readyText(st.Nodes.Ready, st.Nodes.Desired, "node", "nodes"))
	}
}

// finishStatus derives the phase, the message and the Ready condition, and tells when the phase changes.
func (r *clusterRun) finishStatus(before *v1.HostedCluster, stepErr error) {
	hc := r.hc
	hc.Status.ObservedGeneration = hc.Generation
	phase, message := clusterPhase(hc, r.pools, stepErr)
	if r.remark != "" && (phase == v1.ClusterReady || phase == v1.ClusterUpgrading) {
		phase, message = v1.ClusterDegraded, r.remark
	}
	hc.Status.Phase, hc.Status.Message = phase, message
	ready := phase == v1.ClusterReady || phase == v1.ClusterUpgrading
	r.condition(v1.ConditionReady, ready, string(phase), "%s", message)
	if before.Status.Phase != phase {
		kind := corev1.EventTypeNormal
		if phase == v1.ClusterDegraded || phase == v1.ClusterFailed {
			kind = corev1.EventTypeWarning
		}
		r.event(kind, "Phase"+string(phase), "Reconcile", "%s", message)
	}
}

// readyText counts in plain words: "0 of 1 node is ready", "2 of 3 nodes are ready".
func readyText(ready, want int32, one, many string) string {
	if want == 1 {
		return fmt.Sprintf("%d of 1 %s is ready", ready, one)
	}
	return fmt.Sprintf("%d of %d %s are ready", ready, want, many)
}

// clusterPhase puts the cluster's state in one word and one sentence.
func clusterPhase(hc *v1.HostedCluster, pools []v1.NodePool, err error) (v1.ClusterPhase, string) {
	st := hc.Status
	made := st.Version != ""
	// ran: the cluster was ready once. Before that, a part that is not ready is still being made, not broken: the
	// API server of a new cluster is up some seconds before nodes can join it.
	ran := made && st.Phase != "" && st.Phase != v1.ClusterPending && st.Phase != v1.ClusterProvisioning && st.Phase != v1.ClusterFailed
	bad := func(kind string) (string, bool) {
		c := meta.FindStatusCondition(st.Conditions, kind)
		if c == nil {
			return "", !made
		}
		return c.Message, c.Status != metav1.ConditionTrue
	}
	switch {
	case !hc.DeletionTimestamp.IsZero():
		if err != nil {
			return v1.ClusterDeleting, err.Error()
		}
		return v1.ClusterDeleting, st.Message
	case st.Etcd.Restore != nil && st.Etcd.Restore.Result == resultRunning:
		return restorePhase(st, err)
	case hc.Spec.Paused && err == nil:
		return v1.ClusterPaused, "Paused: Cloister changes nothing in this cluster"
	case err != nil && ran:
		return v1.ClusterDegraded, err.Error()
	case isSpecError(err):
		return v1.ClusterFailed, err.Error()
	case err != nil:
		return v1.ClusterProvisioning, err.Error()
	}
	if m, no := bad(v1.ConditionEngineReady); no {
		if ran {
			return v1.ClusterDegraded, m
		}
		return v1.ClusterPending, m
	}
	upgrading := made && len(st.VersionHistory) > 0 && st.VersionHistory[0].Version != st.Version
	for _, kind := range []string{v1.ConditionEtcdReady, v1.ConditionControlPlaneReady, v1.ConditionEndpointReady} {
		m, no := bad(kind)
		switch {
		case !no:
		case upgrading:
			return v1.ClusterUpgrading, fmt.Sprintf("The control plane moves to %s: %s", st.VersionHistory[0].Version, m)
		case ran:
			return v1.ClusterDegraded, m
		default:
			return v1.ClusterProvisioning, firstOf(m, "The control plane is being made")
		}
	}
	if upgrading {
		return v1.ClusterUpgrading, fmt.Sprintf("The control plane moves from %s to %s", st.Version, st.VersionHistory[0].Version)
	}
	for _, p := range pools {
		if p.Status.Phase == v1.PoolDegraded || p.Status.Phase == v1.PoolBlocked {
			return v1.ClusterDegraded, fmt.Sprintf("Pool %s: %s", p.Name, p.Status.Message)
		}
	}
	return v1.ClusterReady, "The cluster runs"
}
