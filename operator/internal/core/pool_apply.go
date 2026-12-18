package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/infra"
)

const (
	annotationMin     = "cluster.x-k8s.io/cluster-api-autoscaler-node-group-min-size"
	annotationMax     = "cluster.x-k8s.io/cluster-api-autoscaler-node-group-max-size"
	capacityPrefix    = "capacity.cluster-autoscaler.kubernetes.io/"
	annotationRotated = "cloister.magesgate.com/rotated"
)

var gvkCloisterMachineTemplate = infrav1.GroupVersion.WithKind("CloisterMachineTemplate")

// poolVersion of the kubelets: its own, or the control plane's. Never ahead of what the control plane runs, so that
// an upgrade reaches the nodes only after the API server.
func poolVersion(p *v1.NodePool, hc *v1.HostedCluster) string {
	if p.Spec.KubernetesVersion != "" && ValidateSkew(hc.Status.Version, p.Spec.KubernetesVersion) == nil {
		return p.Spec.KubernetesVersion
	}
	return hc.Status.Version
}

func poolLabels(p *v1.NodePool) map[string]string {
	l := clusterLabels(p.Spec.ClusterName, roleNode)
	l[v1.LabelPool] = p.Name
	l[labelCAPICluster] = p.Spec.ClusterName
	return l
}

// applyPool makes the templates, the MachineDeployment and the MachineHealthCheck.
func (r *poolRun) applyPool(ctx context.Context, params map[string]any) error {
	p, version := r.pool, poolVersion(r.pool, r.hc)
	if r.provider.Spec.Driver == v1.ProviderPod && params["image"] == "" {
		// Node images are published for some patches only. Cluster API compares what it asked for with what the kubelet
		// says: asking for more would show the node as out of date for ever. An image of the pool's own is its affair.
		image, err := infra.PodNodeVersion(version)
		if err != nil {
			return &specError{Field: "kubernetesVersion", Text: err.Error()}
		}
		version = image
	}
	bootstrap := newObject(gvkKubeadmTemplate, p.Namespace, "")
	bootstrap.Object["spec"] = bootstrapSpec(p, r.provider, version)
	machine, err := r.machineTemplate(params, version)
	if err != nil {
		return err
	}
	for _, t := range []*unstructured.Unstructured{bootstrap, machine} {
		if err := r.ensureTemplate(ctx, t); err != nil {
			return err
		}
	}
	md := r.machineDeployment(bootstrap, machine, version, params)
	if err := apply(ctx, r.Client, md); err != nil {
		return err
	}
	if r.md == nil {
		r.event(corev1.EventTypeNormal, "Created", "Create", "Making the nodes of %s, Kubernetes %s", p.Name, version)
	}
	if err := r.mirrorReplicas(ctx); err != nil {
		return err
	}
	if err := r.applyHealthCheck(ctx); err != nil {
		return err
	}
	return r.collectTemplates(ctx, []*unstructured.Unstructured{bootstrap, machine})
}

// machineTemplate is Cloister's own, or the external provider's.
func (r *poolRun) machineTemplate(params map[string]any, version string) (*unstructured.Unstructured, error) {
	if r.provider.Spec.Type == v1.ProviderClusterAPI {
		e, err := existingPublished(r.hc)
		if err != nil {
			return nil, err
		}
		u, err := renderTemplate(r.provider.Spec.MachineTemplate, templateData{
			Cluster: clusterData(r.hc, e), Namespace: r.pool.Namespace, Parameters: params,
			Pool: map[string]any{"name": r.pool.Name, "version": version},
		})
		if err != nil {
			return nil, &specError{Field: "parameters", Text: fmt.Sprintf("the machineTemplate of %s: %s", r.provider.Name, err)}
		}
		u.SetNamespace(r.pool.Namespace)
		return u, nil
	}
	u := newObject(gvkCloisterMachineTemplate, r.pool.Namespace, "")
	u.Object["spec"] = map[string]any{"template": map[string]any{"spec": map[string]any{"driver": r.provider.Spec.Driver, "parameters": params}}}
	return u, nil
}

// ensureTemplate creates a template under a name made from its content: the same content is the same template, and a
// change is a new one, which Cluster API takes as the sign to replace the nodes.
func (r *poolRun) ensureTemplate(ctx context.Context, u *unstructured.Unstructured) error {
	raw, err := json.Marshal([]any{u.GetAPIVersion(), u.GetKind(), u.Object["spec"]})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	u.SetName(r.pool.Name + "-" + hex.EncodeToString(sum[:5]))
	u.SetLabels(poolLabels(r.pool))
	have := newObject(u.GroupVersionKind(), u.GetNamespace(), u.GetName())
	// Straight from the API server: the kind may be another provider's. See PoolReconciler.Reader.
	err = r.Reader.Get(ctx, client.ObjectKeyFromObject(have), have)
	if !absent(err) {
		return err
	}
	return apply(ctx, r.Client, u)
}

// machineDeployment is the pool in Cluster API's words.
func (r *poolRun) machineDeployment(bootstrap, machine *unstructured.Unstructured, version string, params map[string]any) *unstructured.Unstructured {
	p := r.pool
	u := newObject(gvkMachineDeployment, p.Namespace, p.Name)
	u.SetLabels(poolLabels(p))
	ref := func(o *unstructured.Unstructured) map[string]any {
		return map[string]any{"apiGroup": o.GroupVersionKind().Group, "kind": o.GetKind(), "name": o.GetName()}
	}
	machineLabels := map[string]string{v1.LabelCluster: p.Spec.ClusterName, v1.LabelPool: p.Name, v1.LabelManaged: v1.ManagedBy}
	deletion := map[string]any{}
	if s := p.Spec.Rollout.DrainTimeoutSeconds; s != nil {
		// Cluster API reads 0 as "never give up" as well.
		deletion["nodeDrainTimeoutSeconds"] = int64(*s)
		deletion["nodeVolumeDetachTimeoutSeconds"] = int64(*s)
	}
	spec := map[string]any{
		"clusterName": p.Spec.ClusterName,
		"paused":      false,
		"selector":    map[string]any{"matchLabels": map[string]any{v1.LabelCluster: p.Spec.ClusterName, v1.LabelPool: p.Name}},
		"rollout": map[string]any{"strategy": map[string]any{"type": "RollingUpdate", "rollingUpdate": map[string]any{
			"maxSurge": int64(rolloutSurge(p)), "maxUnavailable": intOrString(p.Spec.Rollout.MaxUnavailable, 0),
		}}},
		"template": map[string]any{
			"metadata": map[string]any{"labels": anyMap(machineLabels)},
			"spec": map[string]any{
				"clusterName": p.Spec.ClusterName, "version": version, "deletion": deletion,
				"bootstrap": map[string]any{"configRef": ref(bootstrap)}, "infrastructureRef": ref(machine),
			},
		},
	}
	annotations := map[string]string{}
	if a := p.Spec.Autoscaling; a != nil {
		annotations[annotationMin], annotations[annotationMax] = fmt.Sprint(a.Min), fmt.Sprint(a.Max)
		for k, val := range capacityHints(r.provider, params) {
			annotations[capacityPrefix+k] = val
		}
		// Afterwards the number is the autoscaler's. Cluster API keeps it when we say nothing.
		if r.md == nil {
			spec["replicas"] = int64(clamp(wantedReplicas(p), a.Min, a.Max))
		}
	} else {
		spec["replicas"] = int64(wantedReplicas(p))
	}
	if after := r.rotation(annotations); after != "" {
		spec["rollout"].(map[string]any)["after"] = after
	}
	u.SetAnnotations(annotations)
	u.Object["spec"] = spec
	return u
}

// rotation answers the rotate-now annotation: every Machine older than the returned time is replaced. The request
// that was answered last stays on the MachineDeployment, with its time.
func (r *poolRun) rotation(annotations map[string]string) string {
	var done, after string
	if r.md != nil {
		done = r.md.GetAnnotations()[annotationRotated]
		after, _, _ = unstructured.NestedString(r.md.Object, "spec", "rollout", "after")
	}
	ask := r.pool.Annotations[v1.AnnotationRotateNow]
	switch {
	case ask == "" || r.md == nil:
		// A new pool's nodes are new already: the request counts as answered.
		if ask != "" {
			annotations[annotationRotated] = ask
		} else if done != "" {
			annotations[annotationRotated] = done
		}
		return after
	case ask == done:
		annotations[annotationRotated] = done
		return after
	}
	annotations[annotationRotated] = ask
	r.event(corev1.EventTypeNormal, "RotationStarted", "Rotate", "Replacing every node of %s", r.pool.Name)
	return time.Now().UTC().Format(time.RFC3339)
}

// capacityHints tell the autoscaler how big a node is while the pool has none to look at.
func capacityHints(provider *v1.NodeProvider, params map[string]any) map[string]string {
	if provider.Spec.Type != v1.ProviderBuiltIn {
		return nil
	}
	out := map[string]string{}
	for hint, keys := range map[string][]string{"cpu": {"cores", "cpu"}, "memory": {"memory"}, "ephemeral-disk": {"diskSize"}} {
		for _, k := range keys {
			if val, ok := params[k]; ok && provider.Spec.Driver != v1.ProviderMetal {
				out[hint] = fmt.Sprint(val)
			}
		}
	}
	return out
}

// mirrorReplicas copies the autoscaler's number to the pool, which is where people look.
func (r *poolRun) mirrorReplicas(ctx context.Context) error {
	if r.pool.Spec.Autoscaling == nil || r.md == nil {
		return nil
	}
	n := int32(nestedInt(r.md.Object, "spec", "replicas"))
	if n == wantedReplicas(r.pool) {
		return nil
	}
	status := r.pool.Status
	old := r.pool.DeepCopy()
	r.pool.Spec.Replicas = &n
	err := r.Patch(ctx, r.pool, client.MergeFrom(old))
	r.pool.Status = status
	return err
}

func (r *poolRun) applyHealthCheck(ctx context.Context) error {
	p, h := r.pool, r.pool.Spec.HealthCheck
	if h.Enabled != nil && !*h.Enabled {
		_, err := deleteAndCheck(ctx, r.Client, newObject(gvkMachineHealthCheck, p.Namespace, p.Name))
		return err
	}
	u := newObject(gvkMachineHealthCheck, p.Namespace, p.Name)
	u.SetLabels(poolLabels(p))
	after := int64(h.UnhealthyAfterSeconds)
	u.Object["spec"] = map[string]any{
		"clusterName": p.Spec.ClusterName,
		"selector":    map[string]any{"matchLabels": map[string]any{v1.LabelCluster: p.Spec.ClusterName, v1.LabelPool: p.Name}},
		"checks": map[string]any{
			"nodeStartupTimeoutSeconds": int64(h.StartupTimeoutSeconds),
			"unhealthyNodeConditions": []any{
				map[string]any{"type": "Ready", "status": "False", "timeoutSeconds": after},
				map[string]any{"type": "Ready", "status": "Unknown", "timeoutSeconds": after},
			},
		},
		"remediation": map[string]any{"triggerIf": map[string]any{"unhealthyLessThanOrEqualTo": intOrString(h.MaxUnhealthy, 1)}},
	}
	return apply(ctx, r.Client, u)
}

// collectTemplates removes the pool's templates that nothing points to any more. keep are the current ones; a
// MachineSet that still has nodes keeps its own.
func (r *poolRun) collectTemplates(ctx context.Context, keep []*unstructured.Unstructured) error {
	p := r.pool
	used := map[string]bool{}
	for _, k := range keep {
		used[k.GetKind()+"/"+k.GetName()] = true
	}
	labels := client.MatchingLabels{v1.LabelCluster: p.Spec.ClusterName, v1.LabelPool: p.Name}
	sets := newList(gvkMachineSet)
	if err := r.List(ctx, sets, client.InNamespace(p.Namespace), labels); err != nil {
		return err
	}
	for _, s := range sets.Items {
		for _, path := range [][]string{{"bootstrap", "configRef"}, {"infrastructureRef"}} {
			ref, _, _ := unstructured.NestedStringMap(s.Object, append([]string{"spec", "template", "spec"}, path...)...)
			used[ref["kind"]+"/"+ref["name"]] = true
		}
	}
	kinds := map[schema.GroupVersionKind]bool{gvkKubeadmTemplate: true, gvkCloisterMachineTemplate: true}
	for _, k := range keep {
		kinds[k.GroupVersionKind()] = true
	}
	if r.provider == nil {
		provider := &v1.NodeProvider{}
		if err := r.Get(ctx, client.ObjectKey{Name: p.Spec.Provider}, provider); err == nil && provider.Spec.MachineTemplate != nil {
			kinds[schema.FromAPIVersionAndKind(provider.Spec.MachineTemplate.APIVersion, provider.Spec.MachineTemplate.Kind)] = true
		}
	}
	for gvk := range kinds {
		l := newList(gvk)
		if err := r.Reader.List(ctx, l, client.InNamespace(p.Namespace), labels); err != nil {
			if absent(err) {
				continue
			}
			return err
		}
		for i := range l.Items {
			t := &l.Items[i]
			if used[t.GetKind()+"/"+t.GetName()] {
				continue
			}
			if err := r.Delete(ctx, t); client.IgnoreNotFound(err) != nil {
				return err
			}
		}
	}
	return nil
}

func wantedReplicas(p *v1.NodePool) int32 {
	if p.Spec.Replicas == nil {
		return 1
	}
	return *p.Spec.Replicas
}

// maxRolloutSurge is the most new nodes a pool makes at once. More would not make a rollout quicker than the hosts
// and the registry allow, and one mistake in a pool would ask this cluster for hundreds of nodes.
const maxRolloutSurge = 50

// rolloutSurge is the pool's maxSurge in nodes. A percentage is of the wanted nodes, rounded up, as Cluster API does;
// of a pool without nodes it is still 1, because Cluster API refuses a rollout that may neither add nor take a node.
func rolloutSurge(p *v1.NodePool) int32 {
	s := p.Spec.Rollout.MaxSurge
	if s == nil {
		return 1
	}
	n, err := intstr.GetScaledValueFromIntOrPercent(s, int(max(wantedReplicas(p), 1)), true)
	if err != nil {
		return 1
	}
	return clamp(int32(min(n, maxRolloutSurge)), 0, maxRolloutSurge)
}

func clamp(n, low, high int32) int32 { return max(low, min(n, high)) }

func intOrString(v *intstr.IntOrString, def int64) any {
	switch {
	case v == nil:
		return def
	case v.Type == intstr.String:
		return v.StrVal
	}
	return int64(v.IntVal)
}
