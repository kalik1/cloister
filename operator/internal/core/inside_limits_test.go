package core

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

var day = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// hostedService is a LoadBalancer Service of a hosted cluster with its node ports, made `age` minutes after `day`.
func hostedService(name string, age, ports int) corev1.Service {
	s := corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: name, UID: types.UID("uid-" + name), CreationTimestamp: metav1.NewTime(day.Add(time.Duration(age) * time.Minute))},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
	}
	for i := range ports {
		s.Spec.Ports = append(s.Spec.Ports, corev1.ServicePort{Name: fmt.Sprint("p", i), Port: int32(80 + i), NodePort: int32(30000 + i), Protocol: corev1.ProtocolTCP})
	}
	return s
}

func names(chosen []published) string {
	var out []string
	for _, p := range chosen {
		out = append(out, p.service.Name)
	}
	return strings.Join(out, " ")
}

func TestChoosePublished(t *testing.T) {
	other := hostedService("own-balancer", 0, 1)
	other.Spec.LoadBalancerClass = ptrTo("example.org/lb")
	plain := hostedService("cluster-ip", 0, 1)
	plain.Spec.Type = corev1.ServiceTypeClusterIP
	going := hostedService("going", 0, 1)
	going.DeletionTimestamp = ptrTo(metav1.NewTime(day))
	noPorts := hostedService("no-node-port-yet", 0, 1)
	noPorts.Spec.Ports[0].NodePort = 0
	twinOf := func(names ...string) map[string]corev1.Service {
		out := map[string]corev1.Service{}
		for _, n := range names {
			out["lb-uid-"+n] = corev1.Service{}
		}
		return out
	}
	for name, tc := range map[string]struct {
		all     []corev1.Service
		have    map[string]corev1.Service
		limit   int
		chosen  string
		leftOut map[string]string // name: reason
	}{
		"all fit":               {[]corev1.Service{hostedService("b", 2, 1), hostedService("a", 1, 2)}, nil, 10, "a b", nil},
		"only those that ask":   {[]corev1.Service{other, plain, going, noPorts, hostedService("a", 1, 1)}, nil, 10, "a", nil},
		"the oldest come first": {[]corev1.Service{hostedService("new", 3, 1), hostedService("old", 1, 1), hostedService("mid", 2, 1)}, nil, 2, "old mid", map[string]string{"new": reasonOverTheLimit}},
		"one that works stays": {[]corev1.Service{hostedService("was-cluster-ip", 1, 1), hostedService("works", 5, 1), hostedService("works-too", 6, 1)},
			twinOf("works", "works-too"), 2, "works works-too", map[string]string{"was-cluster-ip": reasonOverTheLimit}},
		"a lower limit takes the newest": {[]corev1.Service{hostedService("a", 1, 1), hostedService("b", 2, 1), hostedService("c", 3, 1)},
			twinOf("a", "b", "c"), 1, "a", map[string]string{"b": reasonOverTheLimit, "c": reasonOverTheLimit}},
		"same age, by name":        {[]corev1.Service{hostedService("b", 1, 1), hostedService("a", 1, 1)}, nil, 1, "a", map[string]string{"b": reasonOverTheLimit}},
		"as many ports as allowed": {[]corev1.Service{hostedService("wide", 1, maxPublishedPorts)}, nil, 10, "wide", nil},
		"too many ports": {[]corev1.Service{hostedService("wider", 1, maxPublishedPorts+1), hostedService("a", 2, 1)}, twinOf("wider"), 10, "a",
			map[string]string{"wider": reasonTooManyPorts}},
		"too many ports do not count": {[]corev1.Service{hostedService("wider", 1, 500), hostedService("a", 2, 1)}, nil, 1, "a", map[string]string{"wider": reasonTooManyPorts}},
		"a limit of none":             {[]corev1.Service{hostedService("a", 1, 1)}, twinOf("a"), 0, "", map[string]string{"a": reasonOverTheLimit}},
	} {
		chosen, out := choosePublished("demo", tc.all, tc.have, tc.limit, "")
		if names(chosen) != tc.chosen || len(out) != len(tc.leftOut) {
			t.Errorf("%s: chosen %q, left out %d", name, names(chosen), len(out))
		}
		for _, o := range out {
			if tc.leftOut[o.service.Name] != o.reason || !strings.Contains(o.message, "Not published") {
				t.Errorf("%s: %s is left out as %s: %s", name, o.service.Name, o.reason, o.message)
			}
		}
	}
}

func TestPublishedService(t *testing.T) {
	s := hostedService("web", 1, 2)
	s.Spec.LoadBalancerSourceRanges = []string{"192.0.2.0/24"}
	// What a tenant writes on its Service to get an address or a pool of its choice must not come along.
	s.Annotations = map[string]string{"metallb.io/loadBalancerIPs": "192.0.2.1", "metallb.io/address-pool": "internal"}
	s.Spec.LoadBalancerIP = "192.0.2.1"
	s.Spec.ExternalIPs = []string{"192.0.2.2"}
	s.Spec.ExternalTrafficPolicy = corev1.ServiceExternalTrafficPolicyLocal
	for balancer, nodePorts := range map[string]*bool{loadBalancerMetalLB: ptrTo(false), "LoadBalancer": nil, "example.org/lb": nil, "": nil} {
		twin := publishedService("demo", &s, balancer)
		if twin.Namespace != "cloister-demo-nodes" || twin.Name != "lb-uid-web" || twin.Annotations[annotationHostedService] != "shop/web" || len(twin.Annotations) != 1 {
			t.Errorf("%s: %+v", balancer, twin.ObjectMeta)
		}
		sp := twin.Spec
		if sp.LoadBalancerIP != "" || len(sp.ExternalIPs) != 0 || sp.ExternalTrafficPolicy != "" || sp.LoadBalancerClass != nil ||
			sp.Selector[v1.LabelCluster] != "demo" || len(sp.Selector) != 2 || len(sp.LoadBalancerSourceRanges) != 1 {
			t.Errorf("%s: %+v", balancer, sp)
		}
		if got := sp.AllocateLoadBalancerNodePorts; (got == nil) != (nodePorts == nil) || got != nil && *got {
			t.Errorf("%s: node ports on the hosts: %v", balancer, got)
		}
		if len(sp.Ports) != 2 || sp.Ports[1].Port != 81 || sp.Ports[1].TargetPort.IntVal != 30001 || sp.Ports[1].NodePort != 0 {
			t.Errorf("%s: ports %+v", balancer, sp.Ports)
		}
	}
}

func TestQuotas(t *testing.T) {
	count := func(l corev1.ResourceList, name corev1.ResourceName) string {
		q, ok := l[name]
		if !ok {
			return "none"
		}
		return q.String()
	}
	for name, tc := range map[string]struct {
		change    func(*v1.HostedCluster)
		balancers string
		machines  string
		cpu       string
	}{
		"add-on off": {func(*v1.HostedCluster) {}, "0", "none", "none"},
		"add-on on":  {func(h *v1.HostedCluster) { h.Spec.Addons.LoadBalancer = true }, "10", "none", "none"},
		"a limit of its own": {func(h *v1.HostedCluster) {
			h.Spec.Addons = v1.AddonsSpec{LoadBalancer: true, MaxLoadBalancers: ptrTo(int32(3))}
		}, "3", "none", "none"},
		"a limit, add-on off": {func(h *v1.HostedCluster) { h.Spec.Addons.MaxLoadBalancers = ptrTo(int32(3)) }, "0", "none", "none"},
		"nodes and processors": {func(h *v1.HostedCluster) {
			h.Spec.Isolation.Quota = v1.QuotaSpec{Nodes: ptrTo(int32(5)), CPU: ptrTo(resource.MustParse("16"))}
		}, "0", "7", "16"},
	} {
		hc := testCluster()
		tc.change(hc)
		pools := []v1.NodePool{surgePool(3, ptrTo(intstr.FromInt32(1000))), surgePool(1, nil), surgePool(0, nil)}
		nodes, machines := quotas(hc, pools)
		if count(nodes, corev1.ResourceServicesLoadBalancers) != tc.balancers || count(machines, machinesResource) != tc.machines || count(nodes, corev1.ResourceRequestsCPU) != tc.cpu {
			t.Errorf("%s: nodes namespace %v, control plane %v", name, nodes, machines)
		}
	}
}

// publishServices from the list to the twins, the Events and the status, with a limit of 2.
func TestPublishServices(t *testing.T) {
	ctx := context.Background()
	hc := testCluster()
	hc.Spec.Addons = v1.AddonsSpec{LoadBalancer: true, MaxLoadBalancers: ptrTo(int32(2))}
	wide := hostedService("wide", 0, 60)
	a, b, c := hostedService("a", 0, 1), hostedService("b", 0, 1), hostedService("c", 0, 1)
	// c had a twin and an address when the limit was 3, and a twin is left of a Service that is gone.
	c.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{IP: "192.0.2.9"}}
	twin := func(name string) *corev1.Service {
		return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "cloister-demo-nodes", Name: name, Labels: clusterLabels("demo", rolePublished)},
			Spec:   corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, Ports: []corev1.ServicePort{{Port: 80}}},
			Status: corev1.ServiceStatus{LoadBalancer: corev1.LoadBalancerStatus{Ingress: []corev1.LoadBalancerIngress{{IP: "192.0.2.9"}}}}}
	}
	// wide was published before it had 60 ports: its twin goes, and its address with it.
	wide.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{IP: "192.0.2.8"}}
	here := testClient(t, twin("lb-uid-c"), twin("lb-uid-gone"), twin("lb-uid-wide"))
	hosted := testClient(t, &a, &b, &c, &wide)
	r := &clusterRun{ClusterReconciler: &ClusterReconciler{Client: here}, hc: hc,
		cfg: &v1.CloisterConfig{Status: v1.CloisterConfigStatus{Platform: v1.PlatformStatus{LoadBalancer: loadBalancerMetalLB}}}}
	for round := range 2 {
		hc.Status.Addons = nil
		if err := r.publishServices(ctx, hosted); err != nil {
			t.Fatal(err)
		}
		twins := &corev1.ServiceList{}
		if err := here.List(ctx, twins, client.InNamespace("cloister-demo-nodes")); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range twins.Items {
			got = append(got, s.Name)
		}
		// c keeps its twin, because it works; a is the first of the others. b and the Service with 60 ports get none.
		if strings.Join(got, " ") != "lb-uid-a lb-uid-c" {
			t.Fatalf("round %d: twins %v", round, got)
		}
		events := &corev1.EventList{}
		if err := hosted.List(ctx, events, client.InNamespace("shop")); err != nil {
			t.Fatal(err)
		}
		told := map[string]string{}
		for _, e := range events.Items {
			told[e.InvolvedObject.Name] = e.Reason
		}
		if len(events.Items) != 2 || told["b"] != reasonOverTheLimit || told["wide"] != reasonTooManyPorts {
			t.Errorf("round %d: Events %v", round, told)
		}
		for name, address := range map[string]int{"c": 1, "wide": 0} {
			s := &corev1.Service{}
			if err := hosted.Get(ctx, client.ObjectKey{Namespace: "shop", Name: name}, s); err != nil || len(s.Status.LoadBalancer.Ingress) != address {
				t.Errorf("round %d: the address of %s: %v %v", round, name, s.Status.LoadBalancer.Ingress, err)
			}
		}
		st := hc.Status.Addons
		if len(st) != 1 || st[0].Name != addonLoadBalancer || !st[0].Ready ||
			st[0].Message != "2 Services are published. Left out: 1 above the limit (addons.maxLoadBalancers), 1 with more than 50 ports: shop/b, shop/wide" {
			t.Errorf("round %d: status %+v", round, st)
		}
	}

	// The add-on is turned off: every twin goes, and the status line with it.
	hc.Spec.Addons.LoadBalancer, hc.Status.Addons = false, nil
	if err := r.publishServices(ctx, hosted); err != nil {
		t.Fatal(err)
	}
	twins := &corev1.ServiceList{}
	if err := here.List(ctx, twins); err != nil || len(twins.Items) != 0 || len(hc.Status.Addons) != 0 {
		t.Errorf("after turning it off: %d twins, status %v, %v", len(twins.Items), hc.Status.Addons, err)
	}
}

func TestLoadBalancerStatus(t *testing.T) {
	var out []leftOut
	for i := range 8 {
		s := hostedService(fmt.Sprint("s", i), i, 1)
		out = append(out, leftOut{service: &s, reason: reasonOverTheLimit})
	}
	for name, tc := range map[string]struct {
		done    int
		out     []leftOut
		refused []string
		want    string
	}{
		"none":        {0, nil, nil, "0 Services are published"},
		"one":         {1, nil, nil, "1 Service is published"},
		"many names":  {10, out, nil, "10 Services are published. Left out: 8 above the limit (addons.maxLoadBalancers): shop/s0, shop/s1, shop/s2, shop/s3, shop/s4 and 3 more"},
		"quota first": {1, nil, []string{"exceeded quota", "another"}, "1 Service is published. 2 not made yet, this cluster refuses: exceeded quota"},
	} {
		if got := loadBalancerStatus(tc.done, tc.out, tc.refused); got.Message != tc.want || !got.Ready || got.Name != addonLoadBalancer {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// A published Service must reach the nodes whatever they are made of.
func TestPublishedServiceReachesEveryKindOfNode(t *testing.T) {
	s := corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", UID: "u1"},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, Ports: []corev1.ServicePort{{Port: 80, NodePort: 30510}}},
	}
	selector := labels.SelectorFromSet(publishedService("demo", &s, loadBalancerMetalLB).Spec.Selector)
	// As nodeLabels in internal/infra writes them.
	node := func(cluster, role string) labels.Set {
		return labels.Set{v1.LabelCluster: cluster, v1.LabelPool: "workers", v1.LabelMachine: "workers-abc", v1.LabelRole: role, v1.LabelManaged: v1.ManagedBy, "app.kubernetes.io/name": "cloister-node"}
	}
	for name, c := range map[string]struct {
		pod  labels.Set
		want bool
	}{
		"a node that is a pod":             {node("demo", "node"), true},
		"the pod of a virtual machine":     {node("demo", "node-vm"), true},
		"a node of another cluster":        {node("other", "node"), false},
		"a pod that only prepares a disk":  {labels.Set{v1.LabelCluster: "demo", "app": "containerized-data-importer"}, false},
		"a pod with nothing of Cloister's": {labels.Set{"app": "web"}, false},
	} {
		if got := selector.Matches(c.pod); got != c.want {
			t.Errorf("%s: selected %v, want %v", name, got, c.want)
		}
	}
}
