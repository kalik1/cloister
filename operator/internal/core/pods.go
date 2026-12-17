package core

import (
	"errors"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// nonRootUser runs what the image does not name a user for.
const nonRootUser = int64(65532)

func disruptionBudget(cluster, ns, name string, sel metav1.LabelSelector) *policyv1.PodDisruptionBudget {
	one := intstr.FromInt32(1)
	return &policyv1.PodDisruptionBudget{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: clusterLabels(cluster, "")},
		Spec:       policyv1.PodDisruptionBudgetSpec{MaxUnavailable: &one, Selector: &sel},
	}
}

// spread puts replicas on different nodes where there are enough of them.
func spread(sel metav1.LabelSelector) []corev1.TopologySpreadConstraint {
	return []corev1.TopologySpreadConstraint{{
		MaxSkew: 1, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: corev1.ScheduleAnyway, LabelSelector: &sel,
	}}
}

func secretVolume(name, secret string) corev1.Volume {
	return corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{
		Secret: &corev1.SecretVolumeSource{SecretName: secret, DefaultMode: ptrTo(int32(0o440))},
	}}
}

func restrictedPod() *corev1.PodSecurityContext {
	return &corev1.PodSecurityContext{
		RunAsNonRoot: ptrTo(true), RunAsUser: ptrTo(nonRootUser), RunAsGroup: ptrTo(nonRootUser), FSGroup: ptrTo(nonRootUser),
		FSGroupChangePolicy: ptrTo(corev1.FSGroupChangeOnRootMismatch),
		SeccompProfile:      &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}
}

func restrictedContainer() *corev1.SecurityContext {
	return &corev1.SecurityContext{
		AllowPrivilegeEscalation: ptrTo(false), ReadOnlyRootFilesystem: ptrTo(true),
		Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	}
}

// withDefaults gives a component requests where its owner set none.
func withDefaults(r corev1.ResourceRequirements, cpu, memory string) corev1.ResourceRequirements {
	out := *r.DeepCopy()
	if out.Requests == nil {
		out.Requests = corev1.ResourceList{}
	}
	for name, v := range map[corev1.ResourceName]string{corev1.ResourceCPU: cpu, corev1.ResourceMemory: memory} {
		if _, set := out.Requests[name]; set {
			continue
		}
		q := resource.MustParse(v)
		// A request over the limit would be refused.
		if l, limited := out.Limits[name]; limited && l.Cmp(q) < 0 {
			q = l
		}
		out.Requests[name] = q
	}
	return out
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// specError is a wish that cannot be fulfilled. Trying again does not help; what runs keeps running.
type specError struct{ Field, Text string }

func (e *specError) Error() string { return e.Field + ": " + e.Text }

func isSpecError(err error) bool {
	var s *specError
	return errors.As(err, &s)
}
