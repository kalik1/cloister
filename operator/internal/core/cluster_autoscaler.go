package core

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

const (
	// autoscalerTokenLife leaves a controller that is off for some days the time to renew the token at half of it.
	autoscalerTokenLife = 14 * 24 * time.Hour
	// autoscalerAccount is the autoscaler's ServiceAccount in the hosted kube-system: see manifests/autoscaler.yaml.
	autoscalerAccount = "cloister-autoscaler"
	annotationExpires = "cloister.magesgate.com/token-expires"
)

func (r *clusterRun) wantsAutoscaler() bool {
	for _, p := range r.pools {
		if p.Spec.Autoscaling != nil && p.DeletionTimestamp.IsZero() {
			return true
		}
	}
	return false
}

// applyAutoscaler runs one cluster autoscaler next to the control plane while a pool asks for it. It sees only
// this cluster's Machines here, and in the hosted cluster only what an autoscaler must see.
func (r *clusterRun) applyAutoscaler(ctx context.Context, hosted client.Client) error {
	if !r.wantsAutoscaler() {
		for _, o := range autoscalerObjects(r.hc, "") {
			if _, err := deleteAndCheck(ctx, r.Client, o); err != nil {
				return err
			}
		}
		_, err := deleteAndCheck(ctx, r.Client, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: autoscalerName(r.hc.Name), Namespace: r.cpNS()}})
		return err
	}
	if err := r.applyAutoscalerSecret(ctx, hosted); err != nil {
		return fmt.Errorf("the autoscaler's access to the hosted cluster: %w", err)
	}
	rel, err := releaseFor(r.version())
	if err != nil {
		return err
	}
	if err := apply(ctx, r.Client, autoscalerObjects(r.hc, rel.Autoscaler)...); err != nil {
		return err
	}
	return r.reportAutoscaler(ctx)
}

// reportAutoscaler puts the autoscaler's own state in its line of the status. That line comes from what is installed
// in the hosted cluster, which is only its rights there: the program runs here, and may fail here.
func (r *clusterRun) reportAutoscaler(ctx context.Context) error {
	d := &appsv1.Deployment{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: autoscalerName(r.hc.Name)}, d); err != nil {
		return err
	}
	if d.Status.ObservedGeneration >= d.Generation && d.Status.AvailableReplicas > 0 {
		return nil
	}
	text := fmt.Sprintf("the autoscaler does not run: look at the pods of the Deployment %s in %s", d.Name, d.Namespace)
	for i := range r.hc.Status.Addons {
		if a := &r.hc.Status.Addons[i]; a.Name == addonAutoscaler && a.Ready {
			a.Ready, a.Message = false, text
			r.addonsCondition(nil)
		}
	}
	return nil
}

// applyAutoscalerSecret keeps a token that ends on its own. The autoscaler reads the file again when it changes.
func (r *clusterRun) applyAutoscalerSecret(ctx context.Context, hosted client.Client) error {
	name := autoscalerName(r.hc.Name)
	have := &corev1.Secret{}
	err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: name}, have)
	if err != nil && !absent(err) {
		return err
	}
	if end, perr := time.Parse(time.RFC3339, have.Annotations[annotationExpires]); err == nil && perr == nil && time.Until(end) > autoscalerTokenLife/2 {
		return nil
	}
	ca, err := r.kamajiSecret(ctx, tcpName(r.hc.Name)+"-ca")
	if err != nil {
		return err
	}
	req := &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: ptrTo(int64(autoscalerTokenLife / time.Second))}}
	account := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: autoscalerAccount, Namespace: "kube-system"}}
	if err := hosted.SubResource("token").Create(ctx, account, req); err != nil {
		return err
	}
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters["hosted"] = &clientcmdapi.Cluster{Server: r.serviceURL(), CertificateAuthorityData: ca.Data["ca.crt"]}
	cfg.AuthInfos["autoscaler"] = &clientcmdapi.AuthInfo{TokenFile: "/hosted/token"}
	cfg.Contexts["hosted"] = &clientcmdapi.Context{Cluster: "hosted", AuthInfo: "autoscaler"}
	cfg.CurrentContext = "hosted"
	raw, err := clientcmd.Write(*cfg)
	if err != nil {
		return err
	}
	return apply(ctx, r.Client, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: r.cpNS(), Labels: clusterLabels(r.hc.Name, roleAutoscaler),
			Annotations: map[string]string{annotationExpires: req.Status.ExpirationTimestamp.UTC().Format(time.RFC3339)}},
		Data: map[string][]byte{"kubeconfig": raw, "token": []byte(req.Status.Token)},
	})
}

func autoscalerObjects(hc *v1.HostedCluster, image string) []client.Object {
	ns, name, labels := v1.ControlPlaneNamespace(hc.Name), autoscalerName(hc.Name), clusterLabels(hc.Name, roleAutoscaler)
	meta := metav1.ObjectMeta{Name: name, Namespace: ns, Labels: labels}
	read := []string{"get", "list", "watch"}
	return []client.Object{
		&corev1.ServiceAccount{ObjectMeta: meta},
		&rbacv1.Role{ObjectMeta: meta, Rules: []rbacv1.PolicyRule{
			{APIGroups: []string{"cluster.x-k8s.io"}, Resources: []string{"machinedeployments", "machinesets", "machines", "machinepools"}, Verbs: read},
			{APIGroups: []string{"cluster.x-k8s.io"}, Resources: []string{"machinedeployments/scale"}, Verbs: []string{"get", "update", "patch"}},
			// It marks the Machines that are to go.
			{APIGroups: []string{"cluster.x-k8s.io"}, Resources: []string{"machines"}, Verbs: []string{"update", "patch"}},
			{APIGroups: []string{"infrastructure.cloister.magesgate.com"}, Resources: []string{"cloistermachinetemplates"}, Verbs: read},
		}},
		&rbacv1.RoleBinding{ObjectMeta: meta, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: name},
			Subjects: []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: name, Namespace: ns}}},
		&appsv1.Deployment{ObjectMeta: meta, Spec: appsv1.DeploymentSpec{
			Replicas: ptrTo(int32(1)), Selector: ptrTo(roleSelector(hc.Name, roleAutoscaler)), Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					ServiceAccountName: name, SecurityContext: restrictedPod(), EnableServiceLinks: ptrTo(false),
					NodeSelector: hc.Spec.ControlPlane.NodeSelector, Tolerations: hc.Spec.ControlPlane.Tolerations,
					Containers: []corev1.Container{{
						Name: "autoscaler", Image: "registry.k8s.io/autoscaling/cluster-autoscaler:" + image,
						Command: []string{"/cluster-autoscaler"},
						Args: []string{
							// The kubeconfig is the hosted cluster's. Without the second flag the autoscaler would look for
							// the Machines there too; with it, it finds them here, as its own ServiceAccount.
							"--cloud-provider=clusterapi", "--kubeconfig=/hosted/kubeconfig", "--clusterapi-cloud-config-authoritative",
							"--node-group-auto-discovery=clusterapi:namespace=" + ns + ",clusterName=" + hc.Name,
							"--leader-elect=false", "--namespace=kube-system", "--status-config-map-name=cluster-autoscaler-status",
							"--balance-similar-node-groups", "--skip-nodes-with-local-storage=false", "--v=2",
						},
						Resources: withDefaults(corev1.ResourceRequirements{}, "20m", "64Mi"), SecurityContext: restrictedContainer(),
						VolumeMounts: []corev1.VolumeMount{{Name: "hosted", MountPath: "/hosted", ReadOnly: true}},
					}},
					Volumes: []corev1.Volume{secretVolume("hosted", name)},
				},
			},
		}},
	}
}
