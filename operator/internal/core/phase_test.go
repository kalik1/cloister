package core

import (
	"testing"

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
		version, target string
		bad             string
		err             error
		want            v1.ClusterPhase
	}{
		"runs":             {"v1.36.8", "v1.36.8", "", nil, v1.ClusterReady},
		"being made":       {"", "v1.36.8", v1.ConditionEtcdReady, nil, v1.ClusterProvisioning},
		"no engine yet":    {"", "v1.36.8", v1.ConditionEngineReady, nil, v1.ClusterPending},
		"etcd is gone":     {"v1.36.8", "v1.36.8", v1.ConditionEtcdReady, nil, v1.ClusterDegraded},
		"upgrading":        {"v1.36.8", "v1.37.0", "", nil, v1.ClusterUpgrading},
		"refused at first": {"", "v1.36.8", "", errRefused, v1.ClusterFailed},
		"refused later":    {"v1.36.8", "v1.36.8", "", errRefused, v1.ClusterDegraded},
	} {
		hc := testCluster()
		hc.Status = v1.HostedClusterStatus{Version: c.version, VersionHistory: []v1.VersionRecord{{Version: c.target}}, Conditions: conditions(c.bad)}
		if got, text := clusterPhase(hc, nil, c.err); got != c.want || text == "" {
			t.Errorf("%s: %s (%s), want %s", name, got, text, c.want)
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
