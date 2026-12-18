package core

import (
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The autoscaler reads its Machines from this cluster's own API server. Where that listens differs: 6443 with
// kubeadm, 8443 in minikube, 16443 in microk8s. A policy sees the connection after the Service's address was changed
// to the API server's own, so a fixed list of ports would shut the autoscaler in on some of them.
func TestAutoscalerReachesThisClustersAPIServer(t *testing.T) {
	for name, c := range map[string]struct {
		port int32
	}{"kubeadm": {6443}, "minikube": {8443}, "microk8s": {16443}} {
		t.Run(name, func(t *testing.T) {
			cl := testClient(t,
				&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "kubernetes", Namespace: "default"},
					Spec: corev1.ServiceSpec{ClusterIP: "10.152.183.1", ClusterIPs: []string{"10.152.183.1"}, Ports: []corev1.ServicePort{{Name: "https", Port: 443}}}},
				&discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: "kubernetes", Namespace: "default", Labels: map[string]string{discoveryv1.LabelServiceName: "kubernetes"}},
					AddressType: discoveryv1.AddressTypeIPv4, Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"192.0.2.10"}}, {Addresses: []string{"192.0.2.11"}}},
					Ports: []discoveryv1.EndpointPort{{Name: ptrTo("https"), Port: ptrTo(c.port)}}},
				// Of another Service: its addresses and ports must not be opened.
				&discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "default", Labels: map[string]string{discoveryv1.LabelServiceName: "other"}},
					AddressType: discoveryv1.AddressTypeIPv4, Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"192.0.2.99"}}},
					Ports: []discoveryv1.EndpointPort{{Port: ptrTo(int32(22))}}})
			ways, err := kubernetesAddresses(t.Context(), cl)
			if err != nil {
				t.Fatal(err)
			}
			p := autoscalerPolicy(policyInput{Cluster: "demo", Endpoint: &endpoint{Port: 6443}, KubernetesAPI: ways}, "cloister-demo")
			open := map[string][]int32{}
			for _, rule := range p.Spec.Egress {
				for _, to := range rule.To {
					if to.IPBlock == nil {
						continue
					}
					if len(rule.Ports) == 0 {
						t.Errorf("every port of %s is open", to.IPBlock.CIDR)
					}
					for _, port := range rule.Ports {
						open[to.IPBlock.CIDR] = append(open[to.IPBlock.CIDR], port.Port.IntVal)
					}
				}
			}
			want := map[string][]int32{"10.152.183.1/32": {443}, "192.0.2.10/32": {c.port}, "192.0.2.11/32": {c.port}}
			if len(open) != len(want) {
				t.Errorf("open %v, want %v", open, want)
			}
			for cidr, ports := range want {
				if !slices.Equal(open[cidr], ports) {
					t.Errorf("%s is open on %v, want %v", cidr, open[cidr], ports)
				}
			}
		})
	}
	// An address whose ports are not known is left closed, not opened on all of them.
	p := autoscalerPolicy(policyInput{Cluster: "demo", Endpoint: &endpoint{Port: 6443}, KubernetesAPI: []apiPeer{{Addresses: []string{"192.0.2.10"}}}}, "cloister-demo")
	if len(p.Spec.Egress) != 1 {
		t.Errorf("an address without ports made a rule: %+v", p.Spec.Egress)
	}
}
