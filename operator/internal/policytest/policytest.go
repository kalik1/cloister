// Package policytest runs a real API server with the RBAC and the admission policies of the chart, as Helm renders
// them. Tests then ask it as the accounts and people the chart is written for. A reading of the templates would
// prove less: what counts is what the API server does with them.
package policytest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

const (
	// AssetsEnv names the directory with kube-apiserver and etcd: "setup-envtest use 1.33 -p path" prints one.
	AssetsEnv = "KUBEBUILDER_ASSETS"
	// Namespace is where the chart is installed.
	Namespace = v1.SystemNamespace
	// Controller is the user name of the controller's ServiceAccount.
	Controller = "system:serviceaccount:" + Namespace + ":cloister-controller"
	// ControllerAccount is the name of that ServiceAccount.
	ControllerAccount = "cloister-controller"
)

// applied are the kinds of the chart that decide who may do what. Nothing of the chart runs in this API server.
var applied = []string{
	"CustomResourceDefinition", "ServiceAccount", "ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding",
	"ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding",
}

// Env is the API server.
type Env struct {
	// Admin may do everything, as the person who installs the chart.
	Admin  client.Client
	config *rest.Config
	scheme *k8sruntime.Scheme
}

// Start starts the API server, and stops it when the test ends. Without the programs it needs, the test is skipped
// with a line that says how to get them.
func Start(t *testing.T) *Env {
	t.Helper()
	return StartWith(t)
}

// StartWith is Start with values of the chart, as "hostedClusters.enabled=false".
func StartWith(t *testing.T, values ...string) *Env {
	t.Helper()
	// Where the tests must run (CI), a skip would hide that nothing was checked.
	skip := t.Skipf
	if os.Getenv("CLOISTER_POLICY_TESTS") == "required" {
		skip = t.Fatalf
	}
	if os.Getenv(AssetsEnv) == "" {
		skip("no API server to test against: set %s to a directory with kube-apiserver and etcd", AssetsEnv)
	}
	if _, err := exec.LookPath("helm"); err != nil {
		skip("helm is not installed: the chart cannot be rendered")
	}
	server := &envtest.Environment{}
	config, err := server.Start()
	if err != nil {
		t.Fatalf("start the API server: %v", err)
	}
	t.Cleanup(func() { _ = server.Stop() })

	scheme := k8sruntime.NewScheme()
	for _, add := range []func(*k8sruntime.Scheme) error{clientgoscheme.AddToScheme, apiextensionsv1.AddToScheme, v1.AddToScheme, infrav1.AddToScheme, k4allv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	admin, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	e := &Env{Admin: admin, config: config, scheme: scheme}
	e.install(t, Render(t, values...))
	return e
}

// root is the repository's directory.
func root() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

// Render is what Helm makes of the chart with these values.
func Render(t *testing.T, values ...string) []*unstructured.Unstructured {
	t.Helper()
	args := []string{"template", "cloister", filepath.Join(root(), "charts", "cloister"), "--namespace", Namespace, "--kube-version", "1.33.0"}
	for _, v := range values {
		args = append(args, "--set", v)
	}
	cmd := exec.Command("helm", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("render the chart: %v: %s", err, stderr.String())
	}
	return decode(t, out)
}

func decode(t *testing.T, raw []byte) []*unstructured.Unstructured {
	t.Helper()
	var out []*unstructured.Unstructured
	d := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(raw), 4096)
	for {
		u := &unstructured.Unstructured{}
		err := d.Decode(u)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("read the rendered objects: %v", err)
		}
		if len(u.Object) > 0 {
			out = append(out, u)
		}
	}
}

func (e *Env) install(t *testing.T, objs []*unstructured.Unstructured) {
	t.Helper()
	ctx := t.Context()
	e.Create(t, Object("v1", "Namespace", "", Namespace, nil))
	for _, kind := range applied {
		for _, o := range objs {
			if o.GetKind() != kind {
				continue
			}
			if err := e.Admin.Create(ctx, o); err != nil {
				t.Fatalf("install %s %s of the chart: %v", kind, o.GetName(), err)
			}
		}
		if kind == "CustomResourceDefinition" {
			e.waitServed(t, objs)
		}
	}
	e.aggregate(t)
}

// InstallCRDs adds the kinds of another project from a file of this repository, given from its root.
func (e *Env) InstallCRDs(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root(), path))
	if err != nil {
		t.Fatal(err)
	}
	objs := decode(t, raw)
	for _, o := range objs {
		if err := e.Admin.Create(t.Context(), o); err != nil {
			t.Fatalf("install %s: %v", o.GetName(), err)
		}
	}
	e.waitServed(t, objs)
}

// InstallOpenCRD adds a kind with any content, for a project whose definitions are not in this repository.
func (e *Env) InstallOpenCRD(t *testing.T, group, version, kind, plural string) {
	t.Helper()
	open := true
	crd := &apiextensionsv1.CustomResourceDefinition{}
	crd.Name = plural + "." + group
	crd.Spec = apiextensionsv1.CustomResourceDefinitionSpec{
		Group: group, Scope: apiextensionsv1.NamespaceScoped,
		Names: apiextensionsv1.CustomResourceDefinitionNames{Kind: kind, ListKind: kind + "List", Plural: plural, Singular: strings.ToLower(kind)},
		Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{Name: version, Served: true, Storage: true,
			Schema: &apiextensionsv1.CustomResourceValidation{OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{Type: "object", XPreserveUnknownFields: &open}}}},
	}
	u, err := k8sruntime.DefaultUnstructuredConverter.ToUnstructured(crd)
	if err != nil {
		t.Fatal(err)
	}
	o := &unstructured.Unstructured{Object: u}
	o.SetAPIVersion("apiextensions.k8s.io/v1")
	o.SetKind("CustomResourceDefinition")
	e.Create(t, o)
	e.waitServed(t, []*unstructured.Unstructured{o})
}

func (e *Env) waitServed(t *testing.T, objs []*unstructured.Unstructured) {
	t.Helper()
	for _, o := range objs {
		if o.GetKind() != "CustomResourceDefinition" {
			continue
		}
		err := wait.PollUntilContextTimeout(t.Context(), 100*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
			crd := &apiextensionsv1.CustomResourceDefinition{}
			if err := e.Admin.Get(ctx, client.ObjectKey{Name: o.GetName()}, crd); err != nil {
				return false, err
			}
			for _, c := range crd.Status.Conditions {
				if c.Type == apiextensionsv1.Established && c.Status == apiextensionsv1.ConditionTrue {
					return true, nil
				}
			}
			return false, nil
		})
		if err != nil {
			t.Fatalf("the API server does not serve %s: %v", o.GetName(), err)
		}
	}
}

// aggregate does the work of Kubernetes' controller manager, which does not run here: it fills the rules of an
// aggregated ClusterRole in from the ClusterRoles its selectors name.
func (e *Env) aggregate(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	all := &rbacv1.ClusterRoleList{}
	if err := e.Admin.List(ctx, all); err != nil {
		t.Fatal(err)
	}
	for i := range all.Items {
		role := &all.Items[i]
		if role.AggregationRule == nil || strings.HasPrefix(role.Name, "system:") || len(role.Rules) > 0 {
			continue
		}
		for _, sel := range role.AggregationRule.ClusterRoleSelectors {
			parts := &rbacv1.ClusterRoleList{}
			if err := e.Admin.List(ctx, parts, client.MatchingLabels(sel.MatchLabels)); err != nil {
				t.Fatal(err)
			}
			for _, p := range parts.Items {
				role.Rules = append(role.Rules, p.Rules...)
			}
		}
		if len(role.Rules) == 0 {
			continue
		}
		if err := e.Admin.Update(ctx, role); err != nil {
			t.Fatalf("fill in the aggregated ClusterRole %s: %v", role.Name, err)
		}
	}
}

// As is a client that the API server takes for this user. A ServiceAccount's name brings its groups along.
func (e *Env) As(t *testing.T, user string, groups ...string) client.Client {
	t.Helper()
	c, err := client.New(e.ConfigAs(user, groups...), client.Options{Scheme: e.scheme})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ConfigAs is the way to the API server as this user, for a program that makes its own clients.
func (e *Env) ConfigAs(user string, groups ...string) *rest.Config {
	cfg := rest.CopyConfig(e.config)
	groups = append(groups, "system:authenticated")
	if rest, ok := strings.CutPrefix(user, "system:serviceaccount:"); ok {
		ns, _, _ := strings.Cut(rest, ":")
		groups = append(groups, "system:serviceaccounts", "system:serviceaccounts:"+ns)
	}
	cfg.Impersonate = rest.ImpersonationConfig{UserName: user, Groups: groups}
	return cfg
}

// Create makes objects as the administrator.
func (e *Env) Create(t *testing.T, objs ...client.Object) {
	t.Helper()
	for _, o := range objs {
		if err := e.Admin.Create(t.Context(), o); err != nil {
			t.Fatalf("create %T %s: %v", o, o.GetName(), err)
		}
	}
}

// Grant binds a ClusterRole to a user for the whole cluster.
func (e *Env) Grant(t *testing.T, user, clusterRole string) {
	t.Helper()
	e.Create(t, &rbacv1.ClusterRoleBinding{
		ObjectMeta: Meta("", "test-"+user+"-"+clusterRole),
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: clusterRole},
		Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: user}},
	})
}

// WaitActive waits until the API server enforces a policy: it loads a new one a moment after it is created. refused
// is a request the policy must refuse, written so that it changes nothing when it is not refused (a dry run).
func (e *Env) WaitActive(t *testing.T, policy string, refused func(context.Context) error) {
	t.Helper()
	var last error
	err := wait.PollUntilContextTimeout(t.Context(), 200*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		last = refused(ctx)
		return DeniedBy(last, policy), nil
	})
	if err != nil {
		t.Fatalf("the policy %s never refused the request that it must refuse; the last answer was: %v", policy, last)
	}
}

// DeniedBy says whether err is the refusal of this admission policy: not one of RBAC or of a schema, and not a
// rule of the policy that could not be worked out, which the API server refuses in the same way.
func DeniedBy(err error, policy string) bool {
	return err != nil && (apierrors.IsForbidden(err) || apierrors.IsInvalid(err)) &&
		strings.Contains(err.Error(), fmt.Sprintf("ValidatingAdmissionPolicy '%s'", policy)) &&
		!strings.Contains(err.Error(), "resulted in error")
}
