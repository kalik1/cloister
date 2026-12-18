package core

import (
	"testing"

	"k8s.io/apimachinery/pkg/util/intstr"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func surgePool(replicas int32, surge *intstr.IntOrString) v1.NodePool {
	p := testPool(v1.ProviderVM)
	p.Spec.Replicas, p.Spec.Rollout.MaxSurge = &replicas, surge
	return *p
}

func many(n int, p v1.NodePool) []v1.NodePool {
	out := make([]v1.NodePool, n)
	for i := range out {
		out[i] = p
	}
	return out
}

// A pool's own numbers must not raise the limit the pool stands under.
func TestRolloutRoom(t *testing.T) {
	one, thousand, none, all := intstr.FromInt32(1), intstr.FromInt32(1000), intstr.FromInt32(0), intstr.FromString("100%")
	for name, tc := range map[string]struct {
		pools []v1.NodePool
		quota int32
		want  int32
	}{
		"no pools":                    {nil, 10, 0},
		"one pool":                    {[]v1.NodePool{surgePool(3, &one)}, 10, 1},
		"the default surge is 1":      {[]v1.NodePool{surgePool(3, nil)}, 10, 1},
		"a surge of 1000":             {[]v1.NodePool{surgePool(3, &thousand)}, 10, 1},
		"a surge of 100% of 500":      {[]v1.NodePool{surgePool(500, &all)}, 10, 1},
		"three pools":                 {[]v1.NodePool{surgePool(3, &one), surgePool(1, &thousand), surgePool(2, nil)}, 10, 3},
		"an empty pool rolls nothing": {[]v1.NodePool{surgePool(0, &thousand), surgePool(2, &one)}, 10, 1},
		"replaced in place":           {[]v1.NodePool{surgePool(3, &none)}, 10, 0},
		"a thousand pools":            {many(1000, surgePool(1, &one)), 10, 10},
		"a quota of none":             {many(5, surgePool(1, &one)), 0, 0},
	} {
		if got := rolloutRoom(tc.pools, tc.quota); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}

func TestRolloutSurge(t *testing.T) {
	for name, tc := range map[string]struct {
		replicas int32
		surge    *intstr.IntOrString
		want     int32
	}{
		"default":            {3, nil, 1},
		"a number":           {3, ptrTo(intstr.FromInt32(2)), 2},
		"a quarter, up":      {10, ptrTo(intstr.FromString("25%")), 3},
		"all of a big pool":  {500, ptrTo(intstr.FromString("100%")), maxRolloutSurge},
		"more than the most": {3, ptrTo(intstr.FromInt32(1000)), maxRolloutSurge},
		"a share of nothing": {0, ptrTo(intstr.FromString("25%")), 1},
		"none of nothing":    {0, ptrTo(intstr.FromString("0%")), 0},
		"less than none":     {3, ptrTo(intstr.FromInt32(-4)), 0},
		"not a number":       {3, ptrTo(intstr.FromString("many")), 1},
	} {
		if got := rolloutSurge(ptrTo(surgePool(tc.replicas, tc.surge))); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}
