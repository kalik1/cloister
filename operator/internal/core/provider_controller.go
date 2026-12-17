package core

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// ProviderReconciler keeps the built-in NodeProviders and says which providers can be used.
type ProviderReconciler struct {
	client.Client
}

func (r *ProviderReconciler) setup(mgr ctrl.Manager) error {
	if err := mgr.Add(manager.RunnableFunc(r.applyBuiltIns)); err != nil {
		return err
	}
	ofPool := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
		p, ok := o.(*v1.NodePool)
		if !ok {
			return nil
		}
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: p.Spec.Provider}}}
	})
	// What a provider needs is in CloisterConfig's status: user namespaces, the bare-metal service.
	all := handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, _ client.Object) []reconcile.Request {
		l := &v1.NodeProviderList{}
		if err := r.List(ctx, l); err != nil {
			log.FromContext(ctx).Error(err, "list the NodeProviders after a change of the settings")
			return nil
		}
		var out []reconcile.Request
		for _, p := range l.Items {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKey{Name: p.Name}})
		}
		return out
	})
	return ctrl.NewControllerManagedBy(mgr).Named("nodeprovider").For(&v1.NodeProvider{}).
		Watches(&v1.NodePool{}, ofPool).Watches(&v1.CloisterConfig{}, all).Complete(r)
}

// applyBuiltIns writes Cloister's own providers. spec.enabled is left out of them: it is the administrator's.
func (r *ProviderReconciler) applyBuiltIns(ctx context.Context) error {
	all, err := builtInProviders()
	if err != nil {
		return err
	}
	for _, p := range all {
		if err := apply(ctx, r.Client, p); err != nil {
			return err
		}
	}
	return nil
}

// Reconcile checks one provider.
func (r *ProviderReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	p := &v1.NodeProvider{}
	if err := r.Get(ctx, req.NamespacedName, p); err != nil {
		if absent(err) && (req.Name == v1.ProviderVM || req.Name == v1.ProviderPod || req.Name == v1.ProviderMetal) {
			return ctrl.Result{}, r.applyBuiltIns(ctx)
		}
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	before := p.DeepCopy()
	cfg, err := loadConfig(ctx, r.Client)
	if err != nil {
		return ctrl.Result{}, err
	}
	pools := &v1.NodePoolList{}
	if err := r.List(ctx, pools); err != nil {
		return ctrl.Result{}, err
	}
	p.Status.Pools = 0
	for _, pool := range pools.Items {
		if pool.Spec.Provider == p.Name {
			p.Status.Pools++
		}
	}
	var why string
	p.Status.Missing, why = missingRequirements(r.Client, p)
	reason := "Missing"
	if why == "" {
		reason, why = providerProblem(p, cfg)
	}
	p.Status.Ready = why == ""
	if p.Status.Ready {
		reason, why = "Ready", "Pools can use it"
	}
	setCondition(&p.Status.Conditions, p.Generation, v1.ConditionProviderReady, p.Status.Ready, reason, why)
	if !reflect.DeepEqual(before.Status, p.Status) {
		if err := r.Status().Update(ctx, p); err != nil {
			return retryConflict(err)
		}
	}
	// Nothing tells when somebody installs what is missing.
	return ctrl.Result{RequeueAfter: configInterval}, nil
}

// missingRequirements names the kinds this cluster does not serve, and says what they are for.
func missingRequirements(c client.Client, p *v1.NodeProvider) (names []string, why string) {
	var reasons []string
	for _, q := range p.Spec.Requirements {
		gv, err := schema.ParseGroupVersion(q.APIVersion)
		if err == nil && serves(c, gv.WithKind(q.Kind)) {
			continue
		}
		names = append(names, strings.TrimSuffix(q.Kind+"."+gv.Group, "."))
		reasons = append(reasons, firstOf(q.Reason, q.Kind+" of "+q.APIVersion+" is not installed"))
	}
	return names, strings.Join(reasons, " ")
}

// providerProblem finds what is wrong with a provider whose kinds are all there.
func providerProblem(p *v1.NodeProvider, cfg *v1.CloisterConfig) (reason, why string) {
	if p.Spec.ParametersSchema != nil && len(p.Spec.ParametersSchema.Raw) > 0 {
		if _, err := parseSchema(p.Spec.ParametersSchema.Raw); err != nil {
			return "InvalidSchema", err.Error()
		}
	}
	switch p.Spec.Type {
	case v1.ProviderClusterAPI:
		if p.Spec.MachineTemplate == nil {
			return "NoTemplate", "machineTemplate is missing: without it Cloister cannot make machines"
		}
		for name, t := range map[string]*v1.TemplateSpec{"machineTemplate": p.Spec.MachineTemplate, "clusterTemplate": p.Spec.ClusterTemplate} {
			if t != nil && !json.Valid(t.Spec.Raw) {
				return "InvalidTemplate", name + " has no spec that can be read"
			}
		}
	case v1.ProviderBuiltIn:
		switch p.Spec.Driver {
		case "":
			return "NoDriver", "driver is missing: give vm, pod or metal"
		case v1.ProviderPod:
			if !cfg.Status.Platform.UserNamespaces {
				return "NoUserNamespaces", "Not every node of this cluster can run pods in user namespaces. Kubernetes 1.33 with a recent containerd or CRI-O is needed"
			}
		case v1.ProviderMetal:
			if !cfg.Spec.Metal.Enabled {
				return "TurnedOff", fmt.Sprintf("The bare-metal service is off. Turn it on in the CloisterConfig %s: spec.metal.enabled", v1.ConfigName)
			}
		}
	}
	return "", ""
}
