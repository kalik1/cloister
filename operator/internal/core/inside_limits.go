package core

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// What a hosted cluster's LoadBalancer Services take here is shared by all: addresses of the load balancer, ports on
// every host, rules in the nodes' network policy. Whoever is administrator inside a hosted cluster makes Services at
// will, so each of these has a limit.
const (
	// maxPublishedPorts is the most ports of one published Service.
	maxPublishedPorts = 50
	// defaultMaxLoadBalancers stands in for spec.addons.maxLoadBalancers of a cluster stored before the field.
	defaultMaxLoadBalancers = 10
	// maxEventsInside is how many Services are told in one round that they are left out; the others hear it in the
	// next rounds, or read it in the status. Each costs a request to the hosted API server.
	maxEventsInside = 10
	// maxNamesInStatus keeps the status line short.
	maxNamesInStatus = 5

	addonLoadBalancer = "load-balancer"

	reasonTooManyPorts = "TooManyPorts"
	reasonOverTheLimit = "TooManyLoadBalancers"
)

// maxLoadBalancers is how many Services the cluster may publish: none with the add-on off.
func maxLoadBalancers(hc *v1.HostedCluster) int {
	switch {
	case !hc.Spec.Addons.LoadBalancer:
		return 0
	case hc.Spec.Addons.MaxLoadBalancers == nil:
		return defaultMaxLoadBalancers
	}
	return int(max(*hc.Spec.Addons.MaxLoadBalancers, 0))
}

// published is a Service of the hosted cluster with its twin here.
type published struct {
	service, twin *corev1.Service
}

// leftOut is a Service that asks for an address and gets none.
type leftOut struct {
	service         *corev1.Service
	reason, message string
}

// choosePublished picks the Services that get a twin. Those that have one keep it, then the oldest come first: a new
// Service never takes the address of one that works. have are the twins that exist, by name.
func choosePublished(cluster string, all []corev1.Service, have map[string]corev1.Service, limit int, loadBalancer string) ([]published, []leftOut) {
	var chosen []published
	var out []leftOut
	for i := range all {
		s := &all[i]
		if !wantsPublishing(s) {
			continue
		}
		if n := len(s.Spec.Ports); n > maxPublishedPorts {
			out = append(out, leftOut{s, reasonTooManyPorts, fmt.Sprintf("Not published: the Service has %d ports, and at most %d are published. Use fewer ports, or more Services", n, maxPublishedPorts)})
			continue
		}
		if twin := publishedService(cluster, s, loadBalancer); twin != nil {
			chosen = append(chosen, published{s, twin})
		}
	}
	slices.SortFunc(chosen, func(a, b published) int {
		_, hasA := have[a.twin.Name]
		_, hasB := have[b.twin.Name]
		if hasA != hasB {
			if hasA {
				return -1
			}
			return 1
		}
		return cmp.Or(a.service.CreationTimestamp.Compare(b.service.CreationTimestamp.Time), cmp.Compare(serviceKey(a.service), serviceKey(b.service)))
	})
	if len(chosen) > limit {
		for _, p := range chosen[limit:] {
			out = append(out, leftOut{p.service, reasonOverTheLimit, fmt.Sprintf("Not published: this cluster publishes at most %d LoadBalancer Services, and has them. Delete one, or ask who manages the cluster to raise addons.maxLoadBalancers", limit)})
		}
		chosen = chosen[:limit]
	}
	slices.SortFunc(out, func(a, b leftOut) int { return cmp.Compare(serviceKey(a.service), serviceKey(b.service)) })
	return chosen, out
}

func serviceKey(s *corev1.Service) string { return s.Namespace + "/" + s.Name }

// tellInside writes an Event next to a Service that is left out, where its owner looks: `kubectl describe service`.
// The name is fixed, so the Event is written once and comes back when Kubernetes has dropped it, after an hour. An
// Event that cannot be written is not worth stopping for: the status says the same.
func tellInside(ctx context.Context, hosted client.Client, o leftOut) {
	now := metav1.Now()
	s := o.service
	e := &corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Namespace: s.Namespace, Name: "cloister-lb-" + string(s.UID) + "." + strings.ToLower(o.reason)},
		InvolvedObject: corev1.ObjectReference{APIVersion: "v1", Kind: "Service", Namespace: s.Namespace, Name: s.Name, UID: s.UID},
		Type:           corev1.EventTypeWarning, Reason: o.reason, Message: o.message,
		Source:         corev1.EventSource{Component: "cloister"},
		FirstTimestamp: now, LastTimestamp: now, Count: 1,
	}
	if err := hosted.Create(ctx, e); err != nil && !apierrors.IsAlreadyExists(err) {
		log.FromContext(ctx).V(1).Info("cannot write an Event in the hosted cluster", "service", serviceKey(s), "error", err.Error())
	}
}

// loadBalancerStatus is the add-on's line in the cluster's status. It is ready also with Services left out: the
// add-on works, and what a tenant asks for too much is not a fault of the cluster.
func loadBalancerStatus(done int, out []leftOut, refused []string) v1.AddonStatus {
	text := fmt.Sprintf("%d Services are published", done)
	if done == 1 {
		text = "1 Service is published"
	}
	if len(out) > 0 {
		counts := map[string]int{}
		var names []string
		for _, o := range out {
			counts[o.reason]++
			if len(names) < maxNamesInStatus {
				names = append(names, serviceKey(o.service))
			}
		}
		var why []string
		if n := counts[reasonOverTheLimit]; n > 0 {
			why = append(why, fmt.Sprintf("%d above the limit (addons.maxLoadBalancers)", n))
		}
		if n := counts[reasonTooManyPorts]; n > 0 {
			why = append(why, fmt.Sprintf("%d with more than %d ports", n, maxPublishedPorts))
		}
		text += fmt.Sprintf(". Left out: %s: %s", strings.Join(why, ", "), strings.Join(names, ", "))
		if len(out) > len(names) {
			text += fmt.Sprintf(" and %d more", len(out)-len(names))
		}
	}
	if len(refused) > 0 {
		text += fmt.Sprintf(". %d not made yet, this cluster refuses: %s", len(refused), refused[0])
	}
	return v1.AddonStatus{Name: addonLoadBalancer, Ready: true, Message: text}
}
