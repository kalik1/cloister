package core

import (
	"strconv"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
)

// A disk that stops for two seconds must neither make etcd vote nor get an API server restarted.
const stall = 2

func TestEtcdOutlastsAStall(t *testing.T) {
	ms := map[string]int{}
	for _, arg := range etcdArgs("demo", 3, resource.MustParse("2Gi")) {
		if name, value, ok := strings.Cut(arg, "="); ok && (name == "--heartbeat-interval" || name == "--election-timeout") {
			ms[name], _ = strconv.Atoi(value)
		}
	}
	beat, election := ms["--heartbeat-interval"], ms["--election-timeout"]
	if election < 2*stall*1000 {
		t.Errorf("the election timeout is %d ms: a stop of %d s would start a vote", election, stall)
	}
	// etcd refuses to start with less than five heartbeats in an election timeout.
	if beat <= 0 || election < 5*beat {
		t.Errorf("heartbeat %d ms, election timeout %d ms", beat, election)
	}
}

func TestControlPlaneProbesOutlastAStall(t *testing.T) {
	probes := controlPlaneProbes()
	for name, least := range map[string]int64{
		// Until it is restarted, counted in seconds of failing: a restart of all replicas at once is the outage.
		"liveness": 60,
		// A new API server reads everything from etcd before it answers.
		"startup":   180,
		"readiness": 10,
	} {
		p, _ := probes[name].(map[string]any)
		timeout, _ := p["timeoutSeconds"].(int64)
		period, _ := p["periodSeconds"].(int64)
		failures, _ := p["failureThreshold"].(int64)
		if timeout <= stall {
			t.Errorf("%s: an answer may take %d s, a stop of %d s would count as a failure", name, timeout, stall)
		}
		if period*failures < least {
			t.Errorf("%s: gives up after %d s, at least %d are wanted", name, period*failures, least)
		}
	}
}
