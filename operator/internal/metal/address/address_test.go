package address

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func TestResolve(t *testing.T) {
	svc := corev1.Service{Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{
		{Name: PortHTTPS, Port: 443, NodePort: 30443}, {Name: PortHTTP, Port: 80, NodePort: 30080},
	}}}
	balanced := *svc.DeepCopy()
	balanced.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{IP: "192.0.2.50"}}
	config := func(external, node, found string) *v1alpha1.CloisterConfig {
		c := &v1alpha1.CloisterConfig{}
		c.Spec.Metal.ExternalURL, c.Spec.NodeAddress, c.Status.Platform.NodeAddress = external, node, found
		return c
	}
	for name, c := range map[string]struct {
		cfg  *v1alpha1.CloisterConfig
		svc  corev1.Service
		want URLs
		bad  bool
	}{
		"node port":      {config("", "", "192.0.2.1"), svc, URLs{"https://192.0.2.1:30443", "http://192.0.2.1:30080", "192.0.2.1"}, false},
		"chosen node":    {config("", "192.0.2.2", "192.0.2.1"), svc, URLs{"https://192.0.2.2:30443", "http://192.0.2.2:30080", "192.0.2.2"}, false},
		"IPv6":           {config("", "2001:db8::1", ""), svc, URLs{"https://[2001:db8::1]:30443", "http://[2001:db8::1]:30080", "2001:db8::1"}, false},
		"load balancer":  {config("", "", "192.0.2.1"), balanced, URLs{"https://192.0.2.50:443", "http://192.0.2.50:80", "192.0.2.50"}, false},
		"external":       {config("https://boot.example/", "", "192.0.2.1"), svc, URLs{"https://boot.example", "http://boot.example:30080", "boot.example"}, false},
		"not encrypted":  {config("http://boot.example", "", ""), svc, URLs{}, true},
		"nothing known":  {config("", "", ""), svc, URLs{}, true},
		"no port opened": {config("", "", "192.0.2.1"), corev1.Service{}, URLs{}, true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := resolve(c.cfg, &c.svc)
			if (err != nil) != c.bad || got != c.want {
				t.Errorf("got %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}
