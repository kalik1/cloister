package infra

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func clusterThatAllows(networks, classes []string) *v1.HostedCluster {
	return &v1.HostedCluster{ObjectMeta: metav1.ObjectMeta{Name: "demo"},
		Spec: v1.HostedClusterSpec{Isolation: v1.IsolationSpec{AllowedNetworks: networks, AllowedRuntimeClasses: classes}}}
}

func TestCheckNetwork(t *testing.T) {
	for name, tc := range map[string]struct {
		allowed []string
		network string
		want    string // empty: refused
	}{
		"allowed":                       {[]string{"lan/br0"}, "lan/br0", "lan/br0"},
		"nothing is allowed":            {nil, "lan/br0", ""},
		"another name":                  {[]string{"lan/br0"}, "lan/br1", ""},
		"another namespace":             {[]string{"lan/br0"}, "storage/br0", ""},
		"a longer name":                 {[]string{"lan/br0"}, "lan/br01", ""},
		"short is the nodes' namespace": {[]string{"lan/br0"}, "br0", ""},
		"short, allowed in full":        {[]string{"cloister-demo-nodes/br0"}, "br0", "cloister-demo-nodes/br0"},
		"full, allowed as short":        {[]string{"br0"}, "cloister-demo-nodes/br0", "cloister-demo-nodes/br0"},
		"short allows only its own":     {[]string{"br0"}, "lan/br0", ""},
		"a list":                        {[]string{"lan/br0"}, "lan/br0,storage/br0", ""},
		"an interface":                  {[]string{"lan/br0"}, "lan/br0@eth1", ""},
		"a bad entry allows nothing":    {[]string{"*", "lan/*"}, "lan/br0", ""},
	} {
		got, err := CheckNetwork(clusterThatAllows(tc.allowed, nil), tc.network)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

// The drivers are the last gate: they must hold without the check of the pool.
func TestDriversAskTheCluster(t *testing.T) {
	ctx := context.Background()
	no := errors.New("no answer")
	silent := interceptor.Funcs{Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
		if _, ok := obj.(*v1.HostedCluster); ok {
			return no
		}
		return c.Get(ctx, key, obj, opts...)
	}}
	other := &v1.HostedCluster{ObjectMeta: metav1.ObjectMeta{Name: "other"}, Spec: v1.HostedClusterSpec{
		Isolation: v1.IsolationSpec{AllowedNetworks: []string{"lan/br0"}, AllowedRuntimeClasses: []string{"fast"}}}}
	for name, tc := range map[string]struct {
		cluster    *v1.HostedCluster
		funcs      interceptor.Funcs
		driver     string
		parameters string
		reason     string
		used       string // what the node was made with
		err        error
	}{
		"network allowed":            {clusterThatAllows([]string{"lan/br0"}, nil), interceptor.Funcs{}, "vm", `{"network":"lan/br0"}`, "Creating", "lan/br0", nil},
		"short network name":         {clusterThatAllows([]string{"br0"}, nil), interceptor.Funcs{}, "vm", `{"network":"br0"}`, "Creating", "cloister-demo-nodes/br0", nil},
		"network not allowed":        {clusterThatAllows([]string{"lan/br1"}, nil), interceptor.Funcs{}, "vm", `{"network":"lan/br0"}`, "NetworkNotAllowed", "", nil},
		"another cluster's network":  {other, interceptor.Funcs{}, "vm", `{"network":"lan/br0"}`, "NetworkNotAllowed", "", nil},
		"network, no answer":         {clusterThatAllows([]string{"lan/br0"}, nil), silent, "vm", `{"network":"lan/br0"}`, "", "", no},
		"class allowed":              {clusterThatAllows(nil, []string{"kata", "fast"}), interceptor.Funcs{}, "pod", `{"runtimeClassName":"fast"}`, "Creating", "fast", nil},
		"class not allowed":          {clusterThatAllows([]string{"fast"}, []string{"kata"}), interceptor.Funcs{}, "pod", `{"runtimeClassName":"fast"}`, "RuntimeClassNotAllowed", "", nil},
		"another cluster's class":    {other, interceptor.Funcs{}, "pod", `{"runtimeClassName":"fast"}`, "RuntimeClassNotAllowed", "", nil},
		"class, no answer":           {clusterThatAllows(nil, []string{"fast"}), silent, "pod", `{"runtimeClassName":"fast"}`, "", "", no},
		"nothing special, not asked": {other, silent, "pod", ``, "Creating", "", nil},
		"pod network, not asked":     {other, silent, "vm", ``, "Creating", "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			c := testClient(t, tc.funcs, tc.cluster)
			d := map[string]Driver{"vm": NewVMDriver(c, c), "pod": NewPodDriver(c, c)}[tc.driver]
			m := testMachine(t, tc.driver, tc.parameters)
			st, err := d.Ensure(ctx, m)
			if !errors.Is(err, tc.err) || st.Reason != tc.reason || st.Failed || st.Lost {
				t.Fatalf("%+v %v", st, err)
			}
			if strings.HasSuffix(tc.reason, "NotAllowed") && st.RequeueAfter == 0 {
				t.Errorf("nobody would look again: %+v", st)
			}
			made, used := madeWith(t, c, m, tc.driver)
			if made != (tc.reason == "Creating") || used != tc.used {
				t.Errorf("made: %v, with %q", made, used)
			}
		})
	}
}

// madeWith finds the node's workload and the network or runtime class it has.
func madeWith(t *testing.T, c client.Client, m Machine, driver string) (bool, string) {
	t.Helper()
	key := client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}
	if driver == "pod" {
		pod := &corev1.Pod{}
		err := c.Get(context.Background(), key, pod)
		return err == nil, ptr.Deref(pod.Spec.RuntimeClassName, "")
	}
	vm := newObject(kindVM, "", "")
	if err := c.Get(context.Background(), key, vm); err != nil {
		return false, ""
	}
	nets := vm.Object["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["networks"].([]any)
	if len(nets) != 1 {
		t.Errorf("networks: %v", nets)
	}
	multus, _ := nets[0].(map[string]any)["multus"].(map[string]any)
	name, _ := multus["networkName"].(string)
	return true, name
}
