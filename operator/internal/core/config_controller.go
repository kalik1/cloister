package core

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/address"
)

// configInterval is how often the platform is looked at again: nothing tells when somebody installs MetalLB.
const configInterval = time.Minute

// conditionBootReady is there while the bare-metal service is on.
const conditionBootReady = "BootServerReady"

// conditionHostedClusters is there, and False, while hosted clusters are turned off (Options.HostedClustersOff).
const conditionHostedClusters = "HostedClusters"

// ConfigReconciler keeps the one CloisterConfig: it makes it, and writes in it what this cluster offers.
type ConfigReconciler struct {
	client.Client
	Options Options
}

func (r *ConfigReconciler) setup(mgr ctrl.Manager) error {
	if err := mgr.Add(manager.RunnableFunc(r.createIfAbsent)); err != nil {
		return err
	}
	one := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: v1.ConfigName}}}
	})
	b := ctrl.NewControllerManagedBy(mgr).Named("cloisterconfig").
		For(&v1.CloisterConfig{}).Watches(&corev1.Node{}, one, onlyNewOrGone())
	if !r.Options.HostedClustersOff {
		b = b.Watches(&v1.HostedCluster{}, one, headlampListChanges())
	}
	return b.Complete(r)
}

// createIfAbsent makes the settings object once, at start. Deleting it brings it back at the next start or change.
func (r *ConfigReconciler) createIfAbsent(ctx context.Context) error {
	cfg := &v1.CloisterConfig{ObjectMeta: metav1.ObjectMeta{Name: v1.ConfigName}}
	// The boot server is why Cloister is here. Hosted clusters that are turned on later find bare metal on.
	cfg.Spec.Metal.Enabled = r.Options.HostedClustersOff
	err := r.Create(ctx, cfg)
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

// Reconcile writes the status.
func (r *ConfigReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	cfg := &v1.CloisterConfig{}
	if err := r.Get(ctx, req.NamespacedName, cfg); err != nil {
		if apierrors.IsNotFound(err) && req.Name == v1.ConfigName {
			return ctrl.Result{}, r.createIfAbsent(ctx)
		}
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	before := cfg.DeepCopy()
	if r.Options.HostedClustersOff {
		return r.bootServerAlone(ctx, before, cfg)
	}
	engine, err := detectEngine(ctx, r.Client)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("look for the engine: %w", err)
	}
	platform, err := detectPlatform(ctx, r.Client, cfg.Spec, cfg.Status.Platform.NodeAddress)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("look at the platform: %w", err)
	}
	st := &cfg.Status
	st.Version, st.Engine, st.Platform = r.Options.Version, engine, platform
	st.KubernetesVersions = offeredVersions()
	cond := metav1.Condition{Type: v1.ConditionEngineReady, Status: metav1.ConditionTrue, Reason: "Running",
		Message: "Cluster API, Kamaji and cert-manager run", ObservedGeneration: cfg.Generation}
	if missing := engineMissing(engine); len(missing) > 0 {
		cond.Status, cond.Reason = metav1.ConditionFalse, "Missing"
		cond.Message = "These parts do not run: " + strings.Join(missing, ", ")
	}
	meta.SetStatusCondition(&st.Conditions, cond)
	meta.RemoveStatusCondition(&st.Conditions, conditionHostedClusters)
	if err := r.bootURL(ctx, cfg); err != nil {
		return ctrl.Result{}, err
	}
	// The list for Headlamp is the least of this status: what it could not read is told after the rest is saved.
	listErr := r.headlamp(ctx, cfg)
	if !reflect.DeepEqual(before.Status, cfg.Status) {
		if err := r.Status().Update(ctx, cfg); err != nil {
			return retryConflict(err)
		}
	}
	if listErr != nil {
		return ctrl.Result{}, listErr
	}
	return ctrl.Result{RequeueAfter: configInterval}, nil
}

// bootServerAlone writes the status without hosted clusters: the version, and where machines find the boot server. What
// is only about hosted clusters goes away, so nothing old is read as true.
func (r *ConfigReconciler) bootServerAlone(ctx context.Context, before, cfg *v1.CloisterConfig) (ctrl.Result, error) {
	nodes := &corev1.NodeList{}
	if err := r.List(ctx, nodes); err != nil {
		return ctrl.Result{}, fmt.Errorf("look for the address of the nodes: %w", err)
	}
	address := cfg.Spec.NodeAddress
	if address == "" {
		address = nodeAddress(nodes.Items, cfg.Status.Platform.NodeAddress)
	}
	cfg.Status = v1.CloisterConfigStatus{Version: r.Options.Version, Platform: v1.PlatformStatus{NodeAddress: address}, Conditions: cfg.Status.Conditions}
	meta.RemoveStatusCondition(&cfg.Status.Conditions, v1.ConditionEngineReady)
	setCondition(&cfg.Status.Conditions, cfg.Generation, conditionHostedClusters, false, "TurnedOff",
		"Hosted clusters are off: Cloister runs its boot server and the list of hosts alone")
	if err := r.bootURL(ctx, cfg); err != nil {
		return ctrl.Result{}, err
	}
	if !reflect.DeepEqual(before.Status, cfg.Status) {
		if err := r.Status().Update(ctx, cfg); err != nil {
			return retryConflict(err)
		}
	}
	return ctrl.Result{RequeueAfter: configInterval}, nil
}

// bootURL tells where the boot server is found by the machines. Without an address the condition says why: the rest
// of Cloister works all the same. Without hosted clusters the boot server runs whatever the settings say.
func (r *ConfigReconciler) bootURL(ctx context.Context, cfg *v1.CloisterConfig) error {
	cfg.Status.BootURL = ""
	if !cfg.Spec.Metal.Enabled && !r.Options.HostedClustersOff {
		meta.RemoveStatusCondition(&cfg.Status.Conditions, conditionBootReady)
		return nil
	}
	urls, err := address.Resolve(ctx, r.Client, r.Options.SystemNamespace)
	switch {
	case err == nil:
		cfg.Status.BootURL = urls.HTTPS
		setCondition(&cfg.Status.Conditions, cfg.Generation, conditionBootReady, true, "Published", "Machines reach the boot server at "+urls.HTTPS)
	case errors.Is(err, address.ErrUnknown) || apierrors.IsNotFound(err):
		setCondition(&cfg.Status.Conditions, cfg.Generation, conditionBootReady, false, "NoAddress", err.Error())
	default:
		return fmt.Errorf("find the address of the boot server: %w", err)
	}
	return nil
}

// loadConfig reads the settings. Before they exist, the cluster controllers wait.
func loadConfig(ctx context.Context, c client.Client) (*v1.CloisterConfig, error) {
	cfg := &v1.CloisterConfig{}
	if err := c.Get(ctx, client.ObjectKey{Name: v1.ConfigName}, cfg); err != nil {
		return nil, fmt.Errorf("read CloisterConfig %s: %w", v1.ConfigName, err)
	}
	return cfg, nil
}
