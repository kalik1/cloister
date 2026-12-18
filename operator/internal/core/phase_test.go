package core

import (
	"errors"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

var errRefused = &specError{Field: "x", Text: "y"}

func TestPoolPhase(t *testing.T) {
	for name, c := range map[string]struct {
		exist, ready, upToDate int32
		machines               []v1.MachineStatus
		was                    v1.PoolPhase
		err                    error
		want                   v1.PoolPhase
	}{
		"all there":        {2, 2, 2, nil, v1.PoolScaling, nil, v1.PoolReady},
		"coming":           {2, 1, 2, nil, v1.PoolScaling, nil, v1.PoolScaling},
		"lost one":         {2, 1, 2, nil, v1.PoolReady, nil, v1.PoolDegraded},
		"replacing":        {3, 2, 1, nil, v1.PoolReady, nil, v1.PoolUpdating},
		"refused":          {2, 2, 2, nil, v1.PoolReady, errRefused, v1.PoolBlocked},
		"no control plane": {0, 0, 0, nil, "", errNotYet, v1.PoolPending},
		"a failed machine": {2, 1, 2, []v1.MachineStatus{{Name: "a", Phase: "Failed"}}, v1.PoolScaling, nil, v1.PoolDegraded},
	} {
		p := testPool(v1.ProviderVM)
		p.Status = v1.NodePoolStatus{Replicas: c.exist, ReadyReplicas: c.ready, UpToDateReplicas: c.upToDate, Machines: c.machines}
		if got, text := poolPhase(p, testCluster(), c.was, c.err); got != c.want || text == "" {
			t.Errorf("%s: %s (%s), want %s", name, got, text, c.want)
		}
	}
}

func TestClusterPhase(t *testing.T) {
	conditions := func(bad string) (out []metav1.Condition) {
		for _, kind := range []string{v1.ConditionEngineReady, v1.ConditionEtcdReady, v1.ConditionControlPlaneReady, v1.ConditionEndpointReady} {
			status := metav1.ConditionTrue
			if kind == bad {
				status = metav1.ConditionFalse
			}
			out = append(out, metav1.Condition{Type: kind, Status: status, Message: kind})
		}
		return out
	}
	for name, c := range map[string]struct {
		was             v1.ClusterPhase
		version, target string
		bad             string
		err             error
		want            v1.ClusterPhase
	}{
		"runs":             {v1.ClusterReady, "v1.36.8", "v1.36.8", "", nil, v1.ClusterReady},
		"runs at last":     {v1.ClusterProvisioning, "v1.36.8", "v1.36.8", "", nil, v1.ClusterReady},
		"being made":       {"", "", "v1.36.8", v1.ConditionEtcdReady, nil, v1.ClusterProvisioning},
		"no engine yet":    {"", "", "v1.36.8", v1.ConditionEngineReady, nil, v1.ClusterPending},
		"etcd is gone":     {v1.ClusterReady, "v1.36.8", "v1.36.8", v1.ConditionEtcdReady, nil, v1.ClusterDegraded},
		"still gone":       {v1.ClusterDegraded, "v1.36.8", "v1.36.8", v1.ConditionEtcdReady, nil, v1.ClusterDegraded},
		"upgrading":        {v1.ClusterReady, "v1.36.8", "v1.37.0", "", nil, v1.ClusterUpgrading},
		"refused at first": {"", "", "v1.36.8", "", errRefused, v1.ClusterFailed},
		"refused later":    {v1.ClusterReady, "v1.36.8", "v1.36.8", "", errRefused, v1.ClusterDegraded},
		// The API server of a new cluster is up before nodes can join and before it answers every question: that is
		// not a fault of a cluster that never ran.
		"new, API server up, not all there": {v1.ClusterProvisioning, "v1.36.8", "v1.36.8", v1.ConditionControlPlaneReady, nil, v1.ClusterProvisioning},
		"new, an error inside":              {v1.ClusterProvisioning, "v1.36.8", "v1.36.8", "", errors.New("no answer"), v1.ClusterProvisioning},
		"after a failed start":              {v1.ClusterFailed, "v1.36.8", "v1.36.8", v1.ConditionEndpointReady, nil, v1.ClusterProvisioning},
		"ran, an error inside":              {v1.ClusterReady, "v1.36.8", "v1.36.8", "", errors.New("no answer"), v1.ClusterDegraded},
	} {
		hc := testCluster()
		hc.Status = v1.HostedClusterStatus{Phase: c.was, Version: c.version, VersionHistory: []v1.VersionRecord{{Version: c.target}}, Conditions: conditions(c.bad)}
		if got, text := clusterPhase(hc, nil, c.err); got != c.want || text == "" {
			t.Errorf("%s: %s (%s), want %s", name, got, text, c.want)
		}
	}
}

func TestReadyText(t *testing.T) {
	for want, got := range map[string]string{
		"0 of 1 node is ready":          readyText(0, 1, "node", "nodes"),
		"1 of 1 node is ready":          readyText(1, 1, "node", "nodes"),
		"1 of 3 nodes are ready":        readyText(1, 3, "node", "nodes"),
		"0 of 0 nodes are ready":        readyText(0, 0, "node", "nodes"),
		"3 of 3 etcd members are ready": readyText(3, 3, "etcd member", "etcd members"),
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestPlainMachineMessage(t *testing.T) {
	for text, want := range map[string]string{
		"Waiting for a Node with spec.providerID cloister://demo/pods-abc to exist": "It has not joined the cluster yet",
		"Node pods-abc is not ready": "Node pods-abc is not ready",
	} {
		if got := plainMachineMessage(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}

// A cluster whose spec has no snapshots part gets none of the API's defaults: a snapshot by hand must still get a
// volume with a size, and keep its files.
func TestSnapshotDefaults(t *testing.T) {
	hc := testCluster()
	hc.Spec.Etcd.Snapshots = v1.SnapshotSpec{}
	if s := snapshotSpec(hc); s.Keep != 8 || s.Size.String() != "5Gi" || s.Schedule != "0 */6 * * *" || s.Enabled {
		t.Errorf("%+v", s)
	}
	job := snapshotJob(hc, "3.6.8-0", 0, "etcd", "")
	var keep string
	for _, c := range append(job.Template.Spec.InitContainers, job.Template.Spec.Containers...) {
		for _, e := range c.Env {
			if e.Name == "KEEP" {
				keep = e.Value
			}
		}
	}
	if keep != "8" {
		t.Errorf("the rotation keeps %q files", keep)
	}
	hc.Spec.Etcd.Snapshots = v1.SnapshotSpec{Enabled: true, Keep: 2, Size: resource.MustParse("1Gi"), Schedule: "0 3 * * *"}
	if s := snapshotSpec(hc); s.Keep != 2 || s.Size.String() != "1Gi" || s.Schedule != "0 3 * * *" || !s.Enabled {
		t.Errorf("what was asked for was changed: %+v", s)
	}
}

func TestCapacityIsWhatNodesOffer(t *testing.T) {
	node := func(cpu, allocatable string) corev1.Node {
		return corev1.Node{Status: corev1.NodeStatus{
			Capacity:    corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourcePods: resource.MustParse("110")},
			Allocatable: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(allocatable), corev1.ResourcePods: resource.MustParse("110")},
		}}
	}
	// Two pods as nodes on a machine of 16 processors, one processor each.
	sum := addCapacity(nil, []corev1.Node{node("16", "1")})
	sum = addCapacity(sum, []corev1.Node{node("16", "1")})
	if cpu, pods := sum[corev1.ResourceCPU], sum[corev1.ResourcePods]; cpu.String() != "2" || pods.String() != "220" {
		t.Errorf("%s processors, %s pods", cpu.String(), pods.String())
	}
	if addCapacity(nil, nil) != nil {
		t.Error("a cluster without nodes shows a capacity")
	}
}

func TestOtherNetworksAreNamed(t *testing.T) {
	pool := func(name, provider, parameters string, nodes int32) v1.NodePool {
		p := testPool(provider)
		p.Name, p.Status.Replicas = name, nodes
		if parameters != "" {
			p.Spec.Parameters = rawJSON(parameters)
		}
		return *p
	}
	hc := testCluster()
	hc.Spec.Isolation.AllowedNetworks = []string{"lan/br0", "br1"}
	got := otherNetworks(hc, []v1.NodePool{
		pool("plain", v1.ProviderVM, "", 3),
		pool("pods", v1.ProviderPod, `{"network":"lan/br0"}`, 3), // not a parameter of pods
		pool("b", v1.ProviderVM, `{"network":"br1"}`, 0),
		pool("a", v1.ProviderVM, `{"network":"lan/br0","cores":4}`, 2),
		pool("refused", v1.ProviderVM, `{"network":"storage/x"}`, 0),
		pool("from-before", v1.ProviderVM, `{"network":"storage/x"}`, 1),
	})
	want := []string{"pool a on lan/br0", "pool b on cloister-demo-nodes/br1", "pool from-before on storage/x"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	if got := otherNetworks(testCluster(), []v1.NodePool{pool("plain", v1.ProviderVM, `{"cores":4}`, 3)}); len(got) != 0 {
		t.Errorf("a cluster on the pod network: %v", got)
	}
}

// "Isolated" must not be promised for nodes that no policy binds.
func TestIsolatedSaysWhatItDoesNotCover(t *testing.T) {
	onNetwork := testPool(v1.ProviderVM)
	onNetwork.Spec.Parameters = rawJSON(`{"network":"lan/br0"}`)
	off := false
	for name, tc := range map[string]struct {
		engine   string
		policies *bool
		pools    []v1.NodePool
		status   metav1.ConditionStatus
		reason   string
		says     string
	}{
		"enforced":            {"Calico", nil, []v1.NodePool{*testPool(v1.ProviderVM)}, metav1.ConditionTrue, "Enforced", "Calico"},
		"a pool on a network": {"Calico", nil, []v1.NodePool{*testPool(v1.ProviderPod), *onNetwork}, metav1.ConditionFalse, "OtherNetwork", "pool workers on lan/br0"},
		"nothing enforces":    {"", nil, []v1.NodePool{*onNetwork}, metav1.ConditionFalse, "NoPolicyEngine", "Install"},
		"turned off":          {"Calico", &off, []v1.NodePool{*onNetwork}, metav1.ConditionFalse, "TurnedOff", "is off"},
	} {
		hc := testCluster()
		hc.Spec.Isolation = v1.IsolationSpec{NetworkPolicies: tc.policies, AllowedNetworks: []string{"lan/br0"}}
		r := &clusterRun{ClusterReconciler: &ClusterReconciler{}, hc: hc, pools: tc.pools,
			cfg: &v1.CloisterConfig{Status: v1.CloisterConfigStatus{Platform: v1.PlatformStatus{NetworkPolicyEngine: tc.engine}}}}
		r.isolationCondition()
		c := meta.FindStatusCondition(hc.Status.Conditions, v1.ConditionIsolated)
		if c == nil || c.Status != tc.status || c.Reason != tc.reason || !strings.Contains(c.Message, tc.says) {
			t.Errorf("%s: %+v", name, c)
		}
	}
}

func TestWeakestIsolationWins(t *testing.T) {
	var got v1.IsolationLevel
	for _, provider := range []string{v1.ProviderMetal, v1.ProviderPod, v1.ProviderVM} {
		got = weaker(got, poolLevel(provider))
	}
	if got != v1.IsolationSharedKernel {
		t.Errorf("a cluster with a pod pool counts as %s", got)
	}
}

// The autoscaler looks for nodes in the hosted cluster and for Machines in this one. One kubeconfig for both would
// make it look for Cluster API in the hosted cluster, and stop.
func TestAutoscalerLooksForMachinesHere(t *testing.T) {
	for _, o := range autoscalerObjects(testCluster(), "v1.37.0") {
		d, ok := o.(*appsv1.Deployment)
		if !ok {
			continue
		}
		pod := d.Spec.Template.Spec
		args := pod.Containers[0].Args
		if !slices.Contains(args, "--kubeconfig=/hosted/kubeconfig") || !slices.Contains(args, "--clusterapi-cloud-config-authoritative") {
			t.Errorf("%v", args)
		}
		if slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "--cloud-config") }) {
			t.Errorf("a second kubeconfig is given: %v", args)
		}
		if pod.AutomountServiceAccountToken != nil && !*pod.AutomountServiceAccountToken {
			t.Error("without its ServiceAccount's token it cannot read the Machines here")
		}
		return
	}
	t.Error("no Deployment")
}
