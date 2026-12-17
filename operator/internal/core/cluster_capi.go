package core

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/grants"
)

// noCAKey stands where the CA's key would be. Cluster API refuses a Secret without one, but to let workers join it
// uses the certificate alone: the key stays in Kamaji's Secret, and this copy gives nothing away.
const noCAKey = "Not here: Cluster API only checks that this field is not empty. Kamaji keeps the key."

// errNotYet says that something another program makes is not there yet: wait, it is no error.
var errNotYet = errors.New("not there yet")

// applyClusterAPI makes the Cluster API view of the cluster, and the two Secrets Cluster API reads.
func (r *clusterRun) applyClusterAPI(ctx context.Context) error {
	if err := r.applyClusterAPISecrets(ctx); err != nil {
		return err
	}
	meta := metav1.ObjectMeta{Name: r.hc.Name, Namespace: r.cpNS(), Labels: clusterLabels(r.hc.Name, roleControlPlane)}
	meta.Labels[labelCAPICluster] = r.hc.Name
	at := &infrav1.APIEndpoint{Host: r.endpoint.Address, Port: r.endpoint.Port}
	infra, infraGVK, err := r.infraCluster(ctx, meta, at)
	if err != nil {
		return err
	}
	return apply(ctx, r.Client, &infrav1.CloisterControlPlane{
		ObjectMeta: *meta.DeepCopy(),
		Spec:       infrav1.CloisterControlPlaneSpec{Version: r.version(), Replicas: ptrTo(r.hc.Spec.ControlPlane.Replicas), ControlPlaneEndpoint: at},
	}, infra, r.clusterObject(infraGVK))
}

// infraCluster is Cloister's own cluster-wide infrastructure, or the external provider's.
func (r *clusterRun) infraCluster(ctx context.Context, meta metav1.ObjectMeta, at *infrav1.APIEndpoint) (client.Object, schema.GroupVersionKind, error) {
	name := r.hc.Spec.InfrastructureProvider
	if name == "" {
		return &infrav1.CloisterCluster{ObjectMeta: *meta.DeepCopy(), Spec: infrav1.CloisterClusterSpec{ControlPlaneEndpoint: at}},
			infrav1.GroupVersion.WithKind("CloisterCluster"), nil
	}
	p := &v1.NodeProvider{}
	if err := r.Get(ctx, client.ObjectKey{Name: name}, p); err != nil {
		if absent(err) {
			err = &specError{Field: "infrastructureProvider", Text: fmt.Sprintf("there is no NodeProvider %q", name)}
		}
		return nil, schema.GroupVersionKind{}, err
	}
	if p.Spec.ClusterTemplate == nil {
		return nil, schema.GroupVersionKind{}, &specError{Field: "infrastructureProvider", Text: fmt.Sprintf("the NodeProvider %q has no clusterTemplate: leave the field empty to use Cloister's own infrastructure", name)}
	}
	u, err := renderTemplate(p.Spec.ClusterTemplate, templateData{Cluster: clusterData(r.hc, r.endpoint), Namespace: r.cpNS(), Parameters: map[string]any{}})
	if err != nil {
		return nil, schema.GroupVersionKind{}, fmt.Errorf("the clusterTemplate of NodeProvider %s: %w", name, err)
	}
	u.SetName(r.hc.Name)
	u.SetNamespace(r.cpNS())
	u.SetLabels(meta.Labels)
	return u, u.GroupVersionKind(), nil
}

func (r *clusterRun) clusterObject(infra schema.GroupVersionKind) client.Object {
	n := r.hc.Spec.Networking
	u := newObject(gvkCluster, r.cpNS(), r.hc.Name)
	u.SetLabels(clusterLabels(r.hc.Name, roleControlPlane))
	ref := func(gvk schema.GroupVersionKind) map[string]any {
		return map[string]any{"apiGroup": gvk.Group, "kind": gvk.Kind, "name": r.hc.Name}
	}
	u.Object["spec"] = map[string]any{
		"paused": r.hc.Spec.Paused,
		"clusterNetwork": map[string]any{
			"pods": map[string]any{"cidrBlocks": []any{n.PodCIDR}}, "services": map[string]any{"cidrBlocks": []any{n.ServiceCIDR}},
			"serviceDomain": n.DNSDomain,
		},
		"controlPlaneEndpoint": map[string]any{"host": r.endpoint.Address, "port": int64(r.endpoint.Port)},
		"controlPlaneRef":      ref(infrav1.GroupVersion.WithKind("CloisterControlPlane")),
		"infrastructureRef":    ref(infra),
	}
	return u
}

// applyClusterAPISecrets gives Cluster API the administrator's kubeconfig, through the Service, and the CA's
// certificate without its key.
func (r *clusterRun) applyClusterAPISecrets(ctx context.Context) error {
	admin, err := r.kamajiSecret(ctx, grants.AdminSecret(r.hc.Name))
	if err != nil {
		return err
	}
	ca, err := r.kamajiSecret(ctx, grants.CASecret(r.hc.Name))
	if err != nil {
		return err
	}
	kubeconfig, err := kubeconfigFor(admin.Data["admin.conf"], r.serviceURL())
	if err != nil {
		return fmt.Errorf("the administrator kubeconfig that Kamaji wrote: %w", err)
	}
	labels := clusterLabels(r.hc.Name, roleControlPlane)
	labels[labelCAPICluster] = r.hc.Name
	secret := func(name string, data map[string][]byte) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: r.hc.Name + "-" + name, Namespace: r.cpNS(), Labels: labels},
			Type:       secretTypeClusterAPI, Data: data,
		}
	}
	return apply(ctx, r.Client, secret("kubeconfig", map[string][]byte{"value": kubeconfig}), secret("ca", map[string][]byte{
		corev1.TLSCertKey: ca.Data["ca.crt"], corev1.TLSPrivateKeyKey: []byte(noCAKey),
	}))
}

// serviceURL is the hosted API server inside this cluster.
func (r *clusterRun) serviceURL() string {
	return fmt.Sprintf("https://%s.%s.svc:%d", tcpName(r.hc.Name), r.cpNS(), r.endpoint.Port)
}

// kubeconfigFor points every cluster of a kubeconfig to another address.
func kubeconfigFor(raw []byte, server string) ([]byte, error) {
	cfg, err := clientcmd.Load(raw)
	if err != nil {
		return nil, err
	}
	if len(cfg.Clusters) == 0 {
		return nil, errors.New("it names no cluster")
	}
	for _, c := range cfg.Clusters {
		c.Server = server
	}
	return clientcmd.Write(*cfg)
}

// kamajiSecret reads a Secret that Kamaji writes.
func (r *clusterRun) kamajiSecret(ctx context.Context, name string) (*corev1.Secret, error) {
	s := &corev1.Secret{}
	err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: name}, s)
	if absent(err) {
		return nil, errNotYet
	}
	return s, err
}
