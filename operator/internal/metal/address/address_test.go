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

		// What people have in their settings goes on working.
		"a name and a port":     {config("https://boot-1.lab.example:8443", "", ""), svc, URLs{"https://boot-1.lab.example:8443", "http://boot-1.lab.example:30080", "boot-1.lab.example"}, false},
		"an address and a port": {config("https://192.0.2.7:30443/", "", ""), svc, URLs{"https://192.0.2.7:30443", "http://192.0.2.7:30080", "192.0.2.7"}, false},
		"IPv6 and a port":       {config("https://[2001:db8::7]:8443", "", ""), svc, URLs{"https://[2001:db8::7]:8443", "http://[2001:db8::7]:30080", "2001:db8::7"}, false},
		"a short name":          {config("https://boot", "", ""), svc, URLs{"https://boot", "http://boot:30080", "boot"}, false},
		"a node's name":         {config("", "node-1.lab.example", ""), svc, URLs{"https://node-1.lab.example:30443", "http://node-1.lab.example:30080", "node-1.lab.example"}, false},

		// The address stands in scripts that run as root.
		"a command":           {config("https://192.0.2.1$(id):30443", "", ""), svc, URLs{}, true},
		"a quote":             {config("https://boot'x.example", "", ""), svc, URLs{}, true},
		"a second command":    {config("https://boot;id", "", ""), svc, URLs{}, true},
		"a zone":              {config("https://[fe80::1%25$(id)]:30443", "", ""), svc, URLs{}, true},
		"a node's command":    {config("", "192.0.2.1`id`", ""), svc, URLs{}, true},
		"a node's second one": {config("", "node -1", ""), svc, URLs{}, true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := resolve(c.cfg, &c.svc)
			if (err != nil) != c.bad || got != c.want {
				t.Errorf("got %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}
