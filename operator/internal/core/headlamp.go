package core

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

// Headlamp shows several clusters when its kubeconfig names several. Cloister keeps such a kubeconfig for the
// hosted clusters with spec.access.listInHeadlamp, in a ConfigMap of Headlamp's namespace that Headlamp mounts and
// watches (docs/access.md).
//
// The kubeconfig holds no credential. Each cluster's address is the gateway's, at this cluster's own API server:
// Headlamp sends there the token the person signed in with, the API server checks it, and the gateway forwards as
// that person. So nothing is to be kept safe or taken back, and nobody gets in who has no rights here (ADR 0005).
//
// Headlamp sends every token it is given to the address the kubeconfig names. The admission policy
// cloister-controller-headlamp of the chart therefore reads each line of what the controller writes: a line it does
// not know is refused. The file is written one entry a line for that, and the two must change together
// (TestControllerWritesOnlyTheHeadlampList runs the policy on what this code writes).
const (
	// headlampServer is this cluster's API server, as every pod finds it.
	headlampServer = "https://kubernetes.default.svc"
	// headlampCA is where a pod has the certificate authority of this cluster's API server.
	headlampCA = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
	// headlampUser is the one user of the kubeconfig, without a credential.
	headlampUser = "cloister"
	// headlampMaxClusters keeps the file far below what the policy may spend on reading it.
	headlampMaxClusters = 200

	headlampHead     = `{"apiVersion":"v1","kind":"Config","users":[{"name":"` + headlampUser + `","user":{}}],"clusters":[`
	headlampContexts = `],"contexts":[`
	headlampTail     = `]}`
)

// headlampName is a name the policy lets into the list: what ValidateCluster and the CRD ask of a HostedCluster's
// name together. The API server alone takes more ("a.b"), and one such name would have the whole list refused.
var headlampName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,38}[a-z0-9])?$`)

// headlampProxy is the address of a hosted cluster for Headlamp: the gateway's proxy of that cluster.
func headlampProxy(cluster string) string {
	return headlampServer + "/apis/" + api.GroupName + "/" + api.Version + "/" + api.ResourceClusters + "/" + cluster + "/" + api.SubresourceProxy
}

// headlampKubeconfig is the kubeconfig that lists the clusters, as JSON with one entry a line. The names are those
// of HostedClusters: lower-case letters, digits and "-", so nothing in them needs escaping.
func headlampKubeconfig(clusters []string) string {
	lines := []string{headlampHead}
	entries := func(entry func(string) string) {
		for i, c := range clusters {
			line := entry(c)
			if i < len(clusters)-1 {
				line += ","
			}
			lines = append(lines, line)
		}
	}
	entries(func(c string) string {
		return `{"name":"` + c + `","cluster":{"server":"` + headlampProxy(c) + `","certificate-authority":"` + headlampCA + `"}}`
	})
	lines = append(lines, headlampContexts)
	entries(func(c string) string {
		return `{"name":"` + c + `","context":{"cluster":"` + c + `","user":"` + headlampUser + `"}}`
	})
	return strings.Join(append(lines, headlampTail), "\n")
}

// headlampList chooses the clusters Headlamp lists, by name. A cluster that is being deleted leaves the list at
// once. left are those that asked and are not listed, each with its reason.
func headlampList(clusters []v1.HostedCluster, ownName string) (listed, left []string) {
	for i := range clusters {
		c := &clusters[i]
		switch {
		case !c.Spec.Access.ListInHeadlamp || c.DeletionTimestamp != nil:
		case !headlampName.MatchString(c.Name):
			left = append(left, fmt.Sprintf("%s is not listed: a hosted cluster cannot have that name", c.Name))
		default:
			listed = append(listed, c.Name)
		}
	}
	slices.Sort(listed)
	slices.Sort(left)
	if i, found := slices.BinarySearch(listed, ownName); found {
		listed = slices.Delete(listed, i, i+1)
		left = append(left, fmt.Sprintf("%s is not listed: Headlamp calls this cluster %s, and would show the hosted one in its place", ownName, ownName))
	}
	if len(listed) > headlampMaxClusters {
		left = append(left, fmt.Sprintf("%d clusters are not listed: the list holds %d at most, the first by name", len(listed)-headlampMaxClusters, headlampMaxClusters))
		listed = listed[:headlampMaxClusters]
	}
	return listed, left
}

// headlampConfigMap is the ConfigMap Headlamp mounts.
func headlampConfigMap(namespace string, clusters []string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: v1.HeadlampConfigMap, Namespace: namespace, Labels: map[string]string{v1.LabelManaged: v1.ManagedBy}},
		Data:       map[string]string{v1.HeadlampConfigKey: headlampKubeconfig(clusters)},
	}
}

// headlamp keeps the list of clusters for Headlamp, and says in the status what it holds. A list that cannot be
// written is a condition, not an error: nothing else of Cloister depends on it, the rest of the status must be
// saved all the same (hosted clusters wait for status.engine), and the next round, a minute later, tries again.
func (r *ConfigReconciler) headlamp(ctx context.Context, cfg *v1.CloisterConfig) error {
	namespace := r.Options.HeadlampNamespace
	if before := cfg.Status.Headlamp; before != nil && before.Namespace != namespace {
		if err := r.removeHeadlampList(ctx, before.Namespace); err != nil {
			return err
		}
	}
	if namespace == "" {
		cfg.Status.Headlamp = nil
		meta.RemoveStatusCondition(&cfg.Status.Conditions, v1.ConditionHeadlampList)
		return nil
	}
	all := &v1.HostedClusterList{}
	if err := r.List(ctx, all); err != nil {
		return fmt.Errorf("list the hosted clusters for Headlamp: %w", err)
	}
	listed, left := headlampList(all.Items, r.Options.HeadlampClusterName)
	err := r.Get(ctx, client.ObjectKey{Name: namespace}, &corev1.Namespace{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("look for the namespace of Headlamp: %w", err)
	}
	st := &v1.HeadlampStatus{Namespace: namespace, ConfigMap: v1.HeadlampConfigMap, ClusterName: r.Options.HeadlampClusterName}
	var held []string // what the ConfigMap holds if this round cannot write it
	if before := cfg.Status.Headlamp; before != nil {
		held = before.Clusters
	}
	cfg.Status.Headlamp = st
	where := namespace + "/" + v1.HeadlampConfigMap
	set := func(ok bool, reason, message string) {
		setCondition(&cfg.Status.Conditions, cfg.Generation, v1.ConditionHeadlampList, ok, reason, strings.Join(append([]string{message}, left...), ". "))
	}
	if err != nil {
		set(false, "NoNamespace", fmt.Sprintf("There is no namespace %s: Headlamp does not run where Cloister was told at its installation (headlamp.namespace of the chart)", namespace))
		return nil
	}
	if err := apply(ctx, r.Client, headlampConfigMap(namespace, listed)); err != nil {
		// Refused: the roles or the policy of the chart do not match this controller (an upgrade that is half done,
		// for one), or another admission check of that namespace says no. Failed: the API server, or a webhook
		// that does not answer.
		reason := "Failed"
		if apierrors.IsForbidden(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) {
			reason = "Refused"
		}
		set(false, reason, fmt.Sprintf("The list of clusters for Headlamp could not be written to the ConfigMap %s: %v", where, err))
		st.Clusters = held
		return nil
	}
	st.Clusters = listed
	switch len(listed) {
	case 0:
		set(true, "Written", fmt.Sprintf("No hosted cluster is listed in Headlamp (ConfigMap %s)", where))
	case 1:
		set(true, "Written", fmt.Sprintf("Headlamp lists 1 hosted cluster (ConfigMap %s)", where))
	default:
		set(true, "Written", fmt.Sprintf("Headlamp lists %d hosted clusters (ConfigMap %s)", len(listed), where))
	}
	return nil
}

// removeHeadlampList deletes the list Cloister kept where Headlamp was said to be before: a Headlamp that still
// mounts it would go on listing clusters nobody keeps up to date. A ConfigMap of that name that is not Cloister's
// stays.
func (r *ConfigReconciler) removeHeadlampList(ctx context.Context, namespace string) error {
	if namespace == "" {
		return nil
	}
	cm := &corev1.ConfigMap{}
	err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: v1.HeadlampConfigMap}, cm)
	if err == nil && cm.Labels[v1.LabelManaged] == v1.ManagedBy {
		err = r.Delete(ctx, cm)
	}
	if apierrors.IsNotFound(err) || apierrors.IsForbidden(err) {
		// Forbidden: the rights of an older chart. The list stays, and the status no longer names it.
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove the list of clusters for Headlamp from the namespace %s: %w", namespace, err)
	}
	return nil
}

// headlampListChanges lets through what changes the list: a cluster that comes or goes, that is being deleted, or
// whose switch moved. A cluster's status changes all the time, and says nothing here.
func headlampListChanges() builder.WatchesOption {
	return builder.WithPredicates(headlampListChangesPredicate())
}

func headlampListChangesPredicate() predicate.Funcs {
	asks := func(o client.Object) bool {
		c, ok := o.(*v1.HostedCluster)
		return ok && c.Spec.Access.ListInHeadlamp && c.DeletionTimestamp == nil
	}
	return predicate.Funcs{
		CreateFunc:  func(e event.CreateEvent) bool { return asks(e.Object) },
		DeleteFunc:  func(event.DeleteEvent) bool { return true },
		UpdateFunc:  func(e event.UpdateEvent) bool { return asks(e.ObjectOld) != asks(e.ObjectNew) },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}
