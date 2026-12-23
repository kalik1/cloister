package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/event"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/policytest"
)

const headlampPolicy = "cloister-controller-headlamp"

func listedCluster(name string, change ...func(*v1.HostedCluster)) v1.HostedCluster {
	c := testCluster()
	c.Name = name
	c.Spec.Access.ListInHeadlamp = true
	for _, f := range change {
		f(c)
	}
	return *c
}

// Headlamp reads the list with client-go: it must find each cluster at the gateway, and no credential.
func TestHeadlampKubeconfigIsReadAsOneClusterEach(t *testing.T) {
	for _, names := range [][]string{nil, {"demo"}, {"a", "edge-3", "team-1"}} {
		raw := headlampKubeconfig(names)
		cfg, err := clientcmd.Load([]byte(raw))
		if err != nil {
			t.Fatalf("%v: client-go cannot read the list: %v\n%s", names, err, raw)
		}
		if len(cfg.Contexts) != len(names) || len(cfg.Clusters) != len(names) {
			t.Fatalf("%v: got %d contexts and %d clusters", names, len(cfg.Contexts), len(cfg.Clusters))
		}
		for _, n := range names {
			ctx := cfg.Contexts[n]
			if ctx == nil || ctx.Cluster != n || cfg.Clusters[n] == nil {
				t.Fatalf("%s: no context that leads to its cluster: %+v", n, ctx)
			}
			want := "https://kubernetes.default.svc/apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/" + n + "/proxy"
			if c := cfg.Clusters[n]; c.Server != want || c.CertificateAuthority != headlampCA || c.InsecureSkipTLSVerify || len(c.CertificateAuthorityData) != 0 {
				t.Errorf("%s: the cluster is %+v", n, c)
			}
			user := cfg.AuthInfos[ctx.AuthInfo]
			if user == nil {
				t.Fatalf("%s: the context names a user that is not there", n)
			}
			if user.Token != "" || user.TokenFile != "" || user.Exec != nil || user.AuthProvider != nil || user.Username != "" ||
				user.ClientCertificate != "" || len(user.ClientCertificateData) != 0 || len(user.ClientKeyData) != 0 {
				t.Errorf("%s: the list holds a credential: %+v", n, user)
			}
		}
		if strings.HasSuffix(raw, "\n") || strings.Contains(raw, "\n\n") {
			t.Errorf("%v: the policy reads the list line by line, and knows no empty line", names)
		}
	}
}

func TestHeadlampList(t *testing.T) {
	deleting := func(c *v1.HostedCluster) { c.DeletionTimestamp = &metav1.Time{} }
	off := func(c *v1.HostedCluster) { c.Spec.Access.ListInHeadlamp = false }
	listed, left := headlampList([]v1.HostedCluster{
		listedCluster("zeta"), listedCluster("going", deleting), listedCluster("quiet", off), listedCluster("main"), listedCluster("alpha"),
	}, "main")
	if !slices.Equal(listed, []string{"alpha", "zeta"}) {
		t.Errorf("listed %v", listed)
	}
	if len(left) != 1 || !strings.Contains(left[0], "main is not listed") {
		t.Errorf("left out: %v", left)
	}

	// The API server takes names a hosted cluster cannot have: one of them must not cost the others their place.
	listed, left = headlampList([]v1.HostedCluster{listedCluster("team.a"), listedCluster("ok"), listedCluster(strings.Repeat("x", 41)), listedCluster("-a")}, "main")
	if !slices.Equal(listed, []string{"ok"}) || len(left) != 3 || !strings.Contains(left[1], "team.a is not listed") {
		t.Errorf("listed %v, left out: %v", listed, left)
	}

	var many []v1.HostedCluster
	for i := range headlampMaxClusters + 3 {
		many = append(many, listedCluster(fmt.Sprintf("c%04d", i)))
	}
	listed, left = headlampList(many, "main")
	if len(listed) != headlampMaxClusters || listed[0] != "c0000" || len(left) != 1 || !strings.Contains(left[0], "3 clusters are not listed") {
		t.Errorf("of %d clusters, %d are listed; left out: %v", len(many), len(listed), left)
	}
}

func headlampReconciler(t *testing.T, namespace string, objs ...client.Object) *ConfigReconciler {
	t.Helper()
	return &ConfigReconciler{Client: testClient(t, objs...), Options: Options{HeadlampNamespace: namespace, HeadlampClusterName: "main"}}
}

func headlampNamespace(name string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
}

func TestHeadlampListIsWrittenAndTold(t *testing.T) {
	ctx := context.Background()
	demo, quiet := listedCluster("demo"), listedCluster("quiet")
	quiet.Spec.Access.ListInHeadlamp = false
	r := headlampReconciler(t, "headlamp", headlampNamespace("headlamp"), &demo, &quiet)
	cfg := &v1.CloisterConfig{}
	if err := r.headlamp(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: "headlamp", Name: v1.HeadlampConfigMap}, cm); err != nil {
		t.Fatal(err)
	}
	if got := cm.Data[v1.HeadlampConfigKey]; got != headlampKubeconfig([]string{"demo"}) || len(cm.Data) != 1 {
		t.Errorf("the ConfigMap holds %v", cm.Data)
	}
	st := cfg.Status.Headlamp
	if st == nil || st.Namespace != "headlamp" || st.ConfigMap != v1.HeadlampConfigMap || st.ClusterName != "main" || !slices.Equal(st.Clusters, []string{"demo"}) {
		t.Errorf("the status is %+v", st)
	}
	cond := meta.FindStatusCondition(cfg.Status.Conditions, v1.ConditionHeadlampList)
	if cond == nil || cond.Status != metav1.ConditionTrue || !strings.Contains(cond.Message, "1 hosted cluster") {
		t.Errorf("the condition is %+v", cond)
	}
}

// A list that cannot be written is told in the condition and is no error: the reconciler saves the rest of the
// status, which hosted clusters wait for.
func TestHeadlampListThatCannotBeWritten(t *testing.T) {
	demo := listedCluster("demo")
	for reason, failure := range map[string]error{
		"Refused": apierrors.NewBadRequest("admission webhook \"policies.example\" denied the request"),
		"Failed":  apierrors.NewInternalError(errors.New("failed calling webhook")),
	} {
		base := testClient(t, headlampNamespace("headlamp"), &demo).(client.WithWatch)
		r := &ConfigReconciler{Options: Options{HeadlampNamespace: "headlamp", HeadlampClusterName: "main"}, Client: interceptor.NewClient(base, interceptor.Funcs{
			Apply: func(context.Context, client.WithWatch, runtime.ApplyConfiguration, ...client.ApplyOption) error {
				return failure
			},
		})}
		// The ConfigMap was written before with another cluster: it still holds that one, and the status goes on saying so.
		cfg := &v1.CloisterConfig{Status: v1.CloisterConfigStatus{Headlamp: &v1.HeadlampStatus{Namespace: "headlamp", Clusters: []string{"older"}}}}
		if err := r.headlamp(context.Background(), cfg); err != nil {
			t.Fatalf("%s: %v", reason, err)
		}
		c := meta.FindStatusCondition(cfg.Status.Conditions, v1.ConditionHeadlampList)
		if c == nil || c.Status != metav1.ConditionFalse || c.Reason != reason || !strings.Contains(c.Message, "webhook") {
			t.Errorf("%s: condition %+v", reason, c)
		}
		if st := cfg.Status.Headlamp; st == nil || st.Namespace != "headlamp" || !slices.Equal(st.Clusters, []string{"older"}) {
			t.Errorf("%s: status %+v", reason, st)
		}
	}
}

func TestHeadlampListWithoutItsNamespace(t *testing.T) {
	demo := listedCluster("demo")
	r := headlampReconciler(t, "headlamp", &demo)
	cfg := &v1.CloisterConfig{}
	if err := r.headlamp(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	cond := meta.FindStatusCondition(cfg.Status.Conditions, v1.ConditionHeadlampList)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != "NoNamespace" {
		t.Errorf("the condition is %+v", cond)
	}
	if st := cfg.Status.Headlamp; st == nil || len(st.Clusters) != 0 {
		t.Errorf("the status says clusters are listed: %+v", st)
	}
}

// A list where Headlamp was said to be before would go on listing clusters: it goes. Somebody else's ConfigMap of
// that name stays.
func TestHeadlampListLeftBehindIsRemoved(t *testing.T) {
	ctx := context.Background()
	cm := func(namespace string, ours bool) *corev1.ConfigMap {
		c := headlampConfigMap(namespace, []string{"demo"})
		if !ours {
			c.Labels = nil
		}
		return c
	}
	for _, tc := range []struct {
		name, now string
		ours      bool
		gone      bool
	}{
		{"Headlamp moved", "headlamp", true, true},
		{"the list was turned off", "", true, true},
		{"not Cloister's", "headlamp", false, false},
	} {
		r := headlampReconciler(t, tc.now, headlampNamespace("headlamp"), headlampNamespace("old"), cm("old", tc.ours))
		cfg := &v1.CloisterConfig{Status: v1.CloisterConfigStatus{Headlamp: &v1.HeadlampStatus{Namespace: "old"}}}
		if err := r.headlamp(ctx, cfg); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		err := r.Get(ctx, client.ObjectKey{Namespace: "old", Name: v1.HeadlampConfigMap}, &corev1.ConfigMap{})
		if apierrors.IsNotFound(err) != tc.gone {
			t.Errorf("%s: the old list: %v", tc.name, err)
		}
		if tc.now == "" && (cfg.Status.Headlamp != nil || meta.FindStatusCondition(cfg.Status.Conditions, v1.ConditionHeadlampList) != nil) {
			t.Errorf("%s: the status still tells of a list: %+v", tc.name, cfg.Status)
		}
	}
}

func TestHeadlampListChanges(t *testing.T) {
	on, off, deleting := listedCluster("demo"), listedCluster("demo"), listedCluster("demo")
	off.Spec.Access.ListInHeadlamp = false
	deleting.DeletionTimestamp = &metav1.Time{}
	status := listedCluster("demo")
	status.Status.Message = "something else"
	p := headlampListChangesPredicate()
	for _, tc := range []struct {
		name     string
		old, new *v1.HostedCluster
		want     bool
	}{
		{"turned on", &off, &on, true}, {"turned off", &on, &off, true}, {"being deleted", &on, &deleting, true},
		{"only its status", &on, &status, false}, {"off, and something else changed", &off, &off, false},
	} {
		if got := p.Update(event.UpdateEvent{ObjectOld: tc.old, ObjectNew: tc.new}); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
	if !p.Create(event.CreateEvent{Object: &on}) || p.Create(event.CreateEvent{Object: &off}) || !p.Delete(event.DeleteEvent{Object: &off}) {
		t.Error("a listed cluster that comes, and any cluster that goes, change the list; a new one that does not ask does not")
	}
}

// The policy of the chart reads what this code writes, on a real API server: the two must agree, and nothing else
// may pass.
func TestControllerWritesOnlyTheHeadlampList(t *testing.T) {
	e := policytest.Start(t)
	ctx := t.Context()
	as := e.As(t, policytest.Controller)
	e.Create(t, headlampNamespace("headlamp"), headlampNamespace("elsewhere"))
	other := func(namespace, name string, data map[string]string) *corev1.ConfigMap {
		return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}, Data: data}
	}
	list := func(content string) *corev1.ConfigMap {
		return other("headlamp", v1.HeadlampConfigMap, map[string]string{v1.HeadlampConfigKey: content})
	}
	// The controller writes by server-side apply, and has no other way: RBAC gives it this one name, which a plain
	// create cannot be held to.
	e.WaitActive(t, headlampPolicy, func(ctx context.Context) error {
		u, err := toUnstructured(as.Scheme(), list("x"))
		if err != nil {
			return err
		}
		return as.Apply(ctx, client.ApplyConfigurationFromUnstructured(u), client.FieldOwner(v1.FieldOwner), client.ForceOwnership, client.DryRunAll)
	})
	if err := as.Create(ctx, list(headlampKubeconfig(nil)), client.DryRunAll); !apierrors.IsForbidden(err) || strings.Contains(err.Error(), "ValidatingAdmissionPolicy") {
		t.Errorf("RBAC let the controller create a ConfigMap whose name it does not check: %v", err)
	}

	// The longest list the controller writes, of the longest names: the policy must have the means to read it.
	var most []string
	for i := range headlampMaxClusters {
		most = append(most, fmt.Sprintf("c%03d-%s", i, strings.Repeat("x", 35)))
	}
	for _, names := range [][]string{nil, {"demo"}, {"a", "b-2", "edge-3"}, most} {
		if err := apply(ctx, as, headlampConfigMap("headlamp", names)); err != nil {
			t.Fatalf("the controller cannot write its list of %d clusters: %v", len(names), err)
		}
	}

	good := headlampKubeconfig([]string{"demo"})
	swap := func(old, new string) string {
		if !strings.Contains(good, old) {
			t.Fatalf("the list has no %q to change", old)
		}
		return strings.Replace(good, old, new, 1)
	}
	for name, cm := range map[string]*corev1.ConfigMap{
		"another server":               list(swap("https://kubernetes.default.svc/", "https://evil.example/")),
		"another server, same start":   list(swap("https://kubernetes.default.svc/", "https://kubernetes.default.svc.evil.example/")),
		"another path of this cluster": list(swap("/apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/demo/proxy", "/api/v1/namespaces/x/services/y/proxy")),
		"a cluster under another name": list(swap(`{"name":"demo","cluster"`, `{"name":"other","cluster"`)),
		"a context to another cluster": list(swap(`"context":{"cluster":"demo"`, `"context":{"cluster":"other"`)),
		"no check of the certificate":  list(swap(`"certificate-authority":"`+headlampCA+`"`, `"insecure-skip-tls-verify":true`)),
		"another certificate":          list(swap(headlampCA, "/tmp/ca.crt")),
		"a token":                      list(swap(`"user":{}`, `"user":{"token":"x"}`)),
		"a program to run":             list(swap(`"user":{}`, `"user":{"exec":{"command":"sh"}}`)),
		"a second user":                list(swap(`"clusters":[`, `"clusters":[`+"\n"+`{"name":"u","user":{"token":"x"}},`)),
		"Headlamp's name of this one":  list(headlampKubeconfig([]string{"main"})),
		"a name that is none":          list(headlampKubeconfig([]string{"Demo"})),
		"a name with a quote":          list(headlampKubeconfig([]string{`a","x":"b`})),
		"a name too long":              list(headlampKubeconfig([]string{strings.Repeat("a", 41)})),
		"an empty line":                list(good + "\n"),
		"YAML":                         list("apiVersion: v1\nkind: Config\nclusters: []\n"),
		"nothing":                      other("headlamp", v1.HeadlampConfigMap, nil),
		"a second key":                 other("headlamp", v1.HeadlampConfigMap, map[string]string{v1.HeadlampConfigKey: good, "more": "x"}),
		"binary data":                  {ObjectMeta: metav1.ObjectMeta{Namespace: "headlamp", Name: v1.HeadlampConfigMap}, Data: map[string]string{v1.HeadlampConfigKey: good}, BinaryData: map[string][]byte{"more": []byte("x")}},
		"the list in another namespace": func() *corev1.ConfigMap {
			c := list(good)
			c.Namespace = "elsewhere"
			return c
		}(),
	} {
		// The list is there: this is the change a controller that somebody took over would make.
		err := apply(ctx, as, cm)
		if !policytest.DeniedBy(err, headlampPolicy) {
			t.Errorf("%s: the policy %s did not refuse it. The answer was: %v", name, headlampPolicy, err)
		}
	}

	// Any other ConfigMap is out of reach by RBAC already, wherever it is.
	for _, cm := range []*corev1.ConfigMap{other("headlamp", "other", nil), other("kube-system", "aws-auth", nil)} {
		if err := as.Create(ctx, cm); !apierrors.IsForbidden(err) {
			t.Errorf("the controller made the ConfigMap %s/%s: %v", cm.Namespace, cm.Name, err)
		}
	}
	e.Create(t, other("headlamp", "somebody-elses", map[string]string{"a": "b"}))
	if err := as.Get(ctx, client.ObjectKey{Namespace: "headlamp", Name: "somebody-elses"}, &corev1.ConfigMap{}); !apierrors.IsForbidden(err) {
		t.Errorf("the controller read another ConfigMap of Headlamp's namespace: %v", err)
	}

	// A list left where Headlamp was before may be removed, and only removed.
	e.Create(t, headlampConfigMap("elsewhere", []string{"demo"}))
	if err := apply(ctx, as, headlampConfigMap("elsewhere", nil)); !policytest.DeniedBy(err, headlampPolicy) {
		t.Errorf("the controller changed a list outside Headlamp's namespace: %v", err)
	}
	r := &ConfigReconciler{Client: as, Options: Options{HeadlampNamespace: "headlamp", HeadlampClusterName: "main"}}
	if err := r.removeHeadlampList(ctx, "elsewhere"); err != nil {
		t.Fatal(err)
	}
	if err := e.Admin.Get(ctx, client.ObjectKey{Namespace: "elsewhere", Name: v1.HeadlampConfigMap}, &corev1.ConfigMap{}); !apierrors.IsNotFound(err) {
		t.Errorf("the list left behind is still there: %v", err)
	}
}
