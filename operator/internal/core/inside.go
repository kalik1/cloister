package core

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// workInside does what needs the hosted API server: add-ons, kubelet certificates, capacity, published Services.
func (r *clusterRun) workInside(ctx context.Context) error {
	hosted, err := r.hosted(ctx)
	if errors.Is(err, errNotYet) {
		r.waiting = true
		return nil
	}
	if err != nil {
		return err
	}
	nodes := &corev1.NodeList{}
	if err := hosted.List(ctx, nodes); err != nil {
		r.waiting = true
		r.condition(v1.ConditionAddonsReady, false, "Unreachable", "The hosted API server does not answer: %s", err)
		return nil
	}
	if ready, err := r.joinReady(ctx, hosted); err != nil || !ready {
		return err
	}
	r.hc.Status.Capacity = capacity(nodes.Items)
	r.hc.Status.Nodes.Ready = readyNodes(nodes.Items)
	if err := r.applyAddons(ctx, hosted); err != nil {
		return fmt.Errorf("add-ons: %w", err)
	}
	if err := r.approveKubeletCertificates(ctx, hosted); err != nil {
		return fmt.Errorf("kubelet certificates: %w", err)
	}
	if err := r.applyAutoscaler(ctx, hosted); err != nil {
		return fmt.Errorf("autoscaler: %w", err)
	}
	if err := r.publishServices(ctx, hosted); err != nil {
		return fmt.Errorf("publish LoadBalancer Services: %w", err)
	}
	return nil
}

// joinReady looks for what kubeadm join reads. Kamaji writes it after the API server is up, and reports no failure.
func (r *clusterRun) joinReady(ctx context.Context, hosted client.Client) (bool, error) {
	for _, key := range []client.ObjectKey{
		{Namespace: "kube-system", Name: "kubeadm-config"}, {Namespace: "kube-system", Name: "kubelet-config"}, {Namespace: "kube-public", Name: "cluster-info"},
	} {
		err := hosted.Get(ctx, key, &corev1.ConfigMap{})
		if absent(err) {
			r.waiting = true
			r.condition(v1.ConditionControlPlaneReady, false, "Initializing", "No node can join yet: Kamaji has not written the ConfigMap %s. If this lasts, read the log of Kamaji", key)
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

// capacity adds up what people ask about: processors, memory and pods.
func capacity(nodes []corev1.Node) corev1.ResourceList {
	if len(nodes) == 0 {
		return nil
	}
	out := corev1.ResourceList{}
	for _, name := range []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory, corev1.ResourcePods} {
		total := out[name]
		for _, n := range nodes {
			total.Add(n.Status.Capacity[name])
		}
		out[name] = total
	}
	return out
}

func readyNodes(nodes []corev1.Node) int32 {
	var ready int32
	for _, n := range nodes {
		for _, c := range n.Status.Conditions {
			if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue {
				ready++
			}
		}
	}
	return ready
}

// annotationHostedService names, on a Service here, the one of the hosted cluster that it publishes.
const annotationHostedService = "cloister.magesgate.com/hosted-service"

const rolePublished = "published-service"

// publishServices gives LoadBalancer Services of the hosted cluster a twin here, which leads to the node ports of its
// nodes, and tells the hosted cluster the address. inside_limits.go says which Services get one.
func (r *clusterRun) publishServices(ctx context.Context, hosted client.Client) error {
	twins := &corev1.ServiceList{}
	if err := r.List(ctx, twins, client.InNamespace(r.nodesNS()), client.MatchingLabels(clusterLabels(r.hc.Name, rolePublished))); err != nil {
		return err
	}
	have := map[string]corev1.Service{}
	for _, s := range twins.Items {
		have[s.Name] = s
	}
	var chosen []published
	var out []leftOut
	if r.hc.Spec.Addons.LoadBalancer {
		r.waiting = true // nothing tells when a Service appears in there
		all := &corev1.ServiceList{}
		if err := hosted.List(ctx, all); err != nil {
			return err
		}
		chosen, out = choosePublished(r.hc.Name, all.Items, have, maxLoadBalancers(r.hc), r.platform().LoadBalancer)
	}
	// First what goes: the quota counts a twin until it is gone.
	keep := map[string]bool{}
	for _, p := range chosen {
		keep[p.twin.Name] = true
	}
	for name, s := range have {
		if keep[name] {
			continue
		}
		if err := r.Delete(ctx, &s); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	var refused []string
	for _, p := range chosen {
		if err := apply(ctx, r.Client, p.twin); apierrors.IsForbidden(err) {
			// The quota has not seen yet that another twin went, or somebody else limits this namespace.
			refused = append(refused, err.Error())
			continue
		} else if err != nil {
			return err
		}
		if err := reportAddress(ctx, hosted, p.service, have[p.twin.Name].Status.LoadBalancer.Ingress); err != nil {
			return err
		}
	}
	for i, o := range out {
		if _, was := have[twinName(o.service)]; was {
			if err := reportAddress(ctx, hosted, o.service, nil); err != nil {
				return err
			}
		}
		if i < maxEventsInside {
			tellInside(ctx, hosted, o)
		}
	}
	if r.hc.Spec.Addons.LoadBalancer {
		r.hc.Status.Addons = append(r.hc.Status.Addons, loadBalancerStatus(len(chosen)-len(refused), out, refused))
	}
	return nil
}

// wantsPublishing: a LoadBalancer Service that waits for this cluster, and not for a load balancer of its own.
func wantsPublishing(s *corev1.Service) bool {
	return s.Spec.Type == corev1.ServiceTypeLoadBalancer && s.Spec.LoadBalancerClass == nil && s.DeletionTimestamp.IsZero()
}

func twinName(s *corev1.Service) string { return "lb-" + string(s.UID) }

// publishedService is the twin; nil while the Service has no node ports yet. loadBalancer is what gives addresses
// here.
func publishedService(cluster string, s *corev1.Service, loadBalancer string) *corev1.Service {
	twin := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name: twinName(s), Namespace: v1.NodesNamespace(cluster), Labels: clusterLabels(cluster, rolePublished),
			Annotations: map[string]string{annotationHostedService: s.Namespace + "/" + s.Name},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeLoadBalancer, LoadBalancerSourceRanges: s.Spec.LoadBalancerSourceRanges,
			// Virtual machines only: their pods have the node's address, and the label is on the pod as well.
			Selector: map[string]string{v1.LabelCluster: cluster, v1.LabelRole: "node-vm"},
		},
	}
	if loadBalancer == loadBalancerMetalLB {
		// MetalLB brings the traffic to the Service's own address, so the twin needs no port on every host of this
		// cluster: a tenant would use up the range that all share. Any other load balancer keeps its node ports,
		// because most of them (the clouds') send the traffic there.
		twin.Spec.AllocateLoadBalancerNodePorts = ptrTo(false)
	}
	for _, p := range s.Spec.Ports {
		if p.NodePort == 0 {
			return nil
		}
		twin.Spec.Ports = append(twin.Spec.Ports, corev1.ServicePort{
			Name: firstOf(p.Name, "port"), Protocol: p.Protocol, Port: p.Port, TargetPort: intstr.FromInt32(p.NodePort),
		})
	}
	return twin
}

func reportAddress(ctx context.Context, hosted client.Client, s *corev1.Service, got []corev1.LoadBalancerIngress) error {
	var want []corev1.LoadBalancerIngress
	for _, i := range got {
		want = append(want, corev1.LoadBalancerIngress{IP: i.IP, Hostname: i.Hostname})
	}
	same := len(want) == len(s.Status.LoadBalancer.Ingress)
	for i := range want {
		same = same && want[i].IP == s.Status.LoadBalancer.Ingress[i].IP && want[i].Hostname == s.Status.LoadBalancer.Ingress[i].Hostname
	}
	if same {
		return nil
	}
	old := s.DeepCopy()
	s.Status.LoadBalancer.Ingress = want
	return client.IgnoreNotFound(hosted.Status().Patch(ctx, s, client.MergeFrom(old)))
}

// currentNodePorts are the ports the twins lead to, for the network policy of the nodes.
func (r *clusterRun) currentNodePorts(ctx context.Context) ([]int32, error) {
	l := &corev1.ServiceList{}
	if err := r.List(ctx, l, client.InNamespace(r.nodesNS()), client.MatchingLabels(clusterLabels(r.hc.Name, rolePublished))); err != nil {
		return nil, err
	}
	var out []int32
	for _, s := range l.Items {
		for _, p := range s.Spec.Ports {
			out = append(out, p.TargetPort.IntVal)
		}
	}
	return out, nil
}
