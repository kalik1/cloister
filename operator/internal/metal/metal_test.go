package metal

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/cloudconfig"
	"github.com/kalik1/cloister/operator/internal/infra"
	"github.com/kalik1/cloister/operator/internal/metal/address"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/media"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

const ns = "cloister-system"

func cluster(t *testing.T, objects ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{clientgoscheme.AddToScheme, v1alpha1.AddToScheme, infrav1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).
		WithStatusSubresource(&v1alpha1.Host{}, &v1alpha1.BootMedia{}).Build()
}

// freeHost is an approved host that reported just now.
func freeHost(name string, cpus int32, memory string, change func(*v1alpha1.Host)) *v1alpha1.Host {
	seen := metav1.Now()
	h := &v1alpha1.Host{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: map[string]string{"size": memory}},
		Spec:       v1alpha1.HostSpec{Approved: true},
		Status: v1alpha1.HostStatus{LastSeen: &seen, Inventory: &v1alpha1.HostInventory{
			CPUs: cpus, Memory: resource.MustParse(memory), Architecture: "amd64",
			Disks: []v1alpha1.HostDisk{{Name: "sda", Size: resource.MustParse("500G")}},
			NICs:  []v1alpha1.HostNIC{{Name: "eno1", MAC: "52:54:00:00:00:01", Addresses: []string{"192.0.2.20"}}},
		}},
	}
	if change != nil {
		change(h)
	}
	return h
}

func node(t *testing.T, name, parameters string) infra.Machine {
	t.Helper()
	boot, err := cloudconfig.Parse([]byte("#cloud-config\nruncmd:\n- echo CLOISTER_NODE_NAME CLOISTER_PROVIDER_ID token-of-" + name + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return infra.Machine{
		Cluster: "demo", Pool: "racks", Name: name, KubernetesVersion: "v1.36.7", Parameters: []byte(parameters), Bootstrap: boot,
		Object: &infrav1.CloisterMachine{ObjectMeta: metav1.ObjectMeta{Namespace: "cloister-demo", Name: name}, Spec: infrav1.CloisterMachineSpec{Driver: "metal"}},
	}
}

func get(t *testing.T, c client.Client, name string) *v1alpha1.Host {
	t.Helper()
	h := &v1alpha1.Host{}
	if err := c.Get(t.Context(), client.ObjectKey{Namespace: ns, Name: name}, h); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestPick(t *testing.T) {
	hosts := func(h ...*v1alpha1.Host) []v1alpha1.Host {
		var out []v1alpha1.Host
		for _, x := range h {
			out = append(out, *x)
		}
		return out
	}
	old := metav1.NewTime(time.Now().Add(-time.Hour))
	for name, c := range map[string]struct {
		hosts      []v1alpha1.Host
		parameters string
		want       string
		why        []string
	}{
		"the smallest that fits": {hosts(freeHost("big", 32, "128Gi", nil), freeHost("mid", 16, "64Gi", nil), freeHost("small", 4, "16Gi", nil)),
			`{"minCPUs":8,"minMemory":"32Gi"}`, "mid", nil},
		"reserved for this cluster first": {hosts(freeHost("small", 4, "16Gi", nil), freeHost("ours", 32, "128Gi", func(h *v1alpha1.Host) { h.Spec.ReservedFor = "demo" })),
			`{}`, "ours", nil},
		"a graphics card is not wasted": {hosts(freeHost("gpu", 4, "16Gi", func(h *v1alpha1.Host) { h.Status.Inventory.GPUs = []string{"NVIDIA"} }), freeHost("plain", 8, "32Gi", nil)),
			`{}`, "plain", nil},
		"its old cluster gets it back without a new approval": {hosts(freeHost("back", 4, "16Gi", func(h *v1alpha1.Host) {
			h.Spec.Approved, h.Annotations = false, map[string]string{hoststate.AnnotationApprovedFor: "cloister-demo/demo"}
		})), `{}`, "back", nil},
		"by label": {hosts(freeHost("a", 4, "16Gi", nil), freeHost("b", 8, "32Gi", nil)), `{"hostSelector":{"size":"32Gi"}}`, "b", nil},
		"none": {hosts(
			freeHost("a", 4, "16Gi", func(h *v1alpha1.Host) { h.Spec.Approved = false }),
			freeHost("b", 4, "16Gi", func(h *v1alpha1.Host) { h.Spec.ReservedFor = "other" }),
			freeHost("c", 4, "16Gi", func(h *v1alpha1.Host) { h.Status.ClaimedBy = &v1alpha1.HostClaim{} }),
			freeHost("d", 4, "16Gi", func(h *v1alpha1.Host) { h.Status.LastSeen = &old }),
			freeHost("e", 4, "16Gi", func(h *v1alpha1.Host) { h.Spec.Maintenance = true }),
			freeHost("f", 4, "16Gi", func(h *v1alpha1.Host) { h.Spec.InstallDisk = "sdz" }),
			freeHost("g", 4, "16Gi", func(h *v1alpha1.Host) { h.Spec.Hostname = "a b; reboot" }),
			freeHost("h", 4, "8Gi", nil), freeHost("i", 4, "8Gi", nil),
			freeHost("j", 4, "16Gi", func(h *v1alpha1.Host) {
				h.Spec.Approved, h.Annotations = false, map[string]string{hoststate.AnnotationApprovedFor: "cloister-other/demo"}
			}),
		), `{"minMemory":"16Gi"}`, "", []string{"1 waiting for approval", "1 kept for the cluster whose node they ran", "1 reserved for another cluster", "1 in use", "1 off", "1 in maintenance", "no disk sdz", "hostname", "2 with less memory than 16Gi"}},
		"empty inventory": {nil, `{}`, "", []string{"the inventory is empty"}},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := parseParameters([]byte(c.parameters))
			if err != nil {
				t.Fatal(err)
			}
			fit, why := pick(c.hosts, v1alpha1.HostClaim{Cluster: "demo", Namespace: "cloister-demo"}, p, time.Now())
			if c.want != "" {
				if len(fit) == 0 || fit[0].Name != c.want {
					t.Errorf("got %v (%s)", fit, why)
				}
				return
			}
			if len(fit) != 0 {
				t.Errorf("took %s", fit[0].Name)
			}
			for _, w := range c.why {
				if !strings.Contains(why, w) {
					t.Errorf("%q is missing in %q", w, why)
				}
			}
		})
	}
}

func TestDriver(t *testing.T) {
	ctx := t.Context()
	c := cluster(t, freeHost("one", 8, "32Gi", nil), freeHost("two", 16, "64Gi", nil))
	d := NewDriver(c, c, Options{})

	s, err := d.Ensure(ctx, node(t, "m1", `{}`))
	if err != nil || s.Workload != "Host/cloister-system/one" || s.Provisioned || s.Failed {
		t.Fatalf("%+v, %v", s, err)
	}
	h := get(t, c, "one")
	if h.Status.Phase != v1alpha1.HostClaimed || h.Status.ClaimedBy.Machine != "m1" {
		t.Errorf("%+v", h.Status)
	}
	in, err := hostrecord.LoadInstall(ctx, c, h)
	if err != nil || in == nil || in.Claim != *h.Status.ClaimedBy || in.Task == "" {
		t.Fatalf("install %+v, %v", in, err)
	}
	if text := string(in.Ignition); strings.Contains(text, "CLOISTER_NODE_NAME") {
		t.Error("a placeholder is left")
	}

	// The same machine again keeps its host and its task; another one gets the other host; a third waits.
	if s, _ = d.Ensure(ctx, node(t, "m1", `{}`)); s.Workload != "Host/cloister-system/one" {
		t.Errorf("%+v", s)
	}
	if again, _ := hostrecord.LoadInstall(ctx, c, h); again.Task != in.Task {
		t.Error("the data was made again for no reason")
	}
	if s, _ = d.Ensure(ctx, node(t, "m2", `{}`)); s.Workload != "Host/cloister-system/two" {
		t.Errorf("%+v", s)
	}
	if s, _ = d.Ensure(ctx, node(t, "m3", `{}`)); s.Reason != "NoFreeHost" || s.Message != "No free machine: 2 in use." {
		t.Errorf("%+v", s)
	}

	// The machine takes its data. The driver must not leave it there a second time.
	h = get(t, c, "one")
	hoststate.Installing(h, "sda")
	if err := c.Status().Update(ctx, h); err != nil {
		t.Fatal(err)
	}
	if err := hostrecord.TakeInstall(ctx, c, h, in.Task); err != nil {
		t.Fatal(err)
	}
	if s, _ = d.Ensure(ctx, node(t, "m1", `{}`)); s.Reason != "Installing" {
		t.Errorf("%+v", s)
	}
	if again, _ := hostrecord.LoadInstall(ctx, c, h); again != nil {
		t.Error("the bootstrap data came back")
	}
	hoststate.Written(h)
	if err := c.Status().Update(ctx, h); err != nil {
		t.Fatal(err)
	}
	s, _ = d.Ensure(ctx, node(t, "m1", `{}`))
	if !s.Provisioned || len(s.Addresses) != 2 || s.Addresses[1].Address != "192.0.2.20" {
		t.Errorf("%+v", s)
	}

	for _, m := range []string{"m1", "m2"} {
		if done, err := d.Delete(ctx, node(t, m, `{}`)); !done || err != nil {
			t.Errorf("delete %s: %v %v", m, done, err)
		}
	}
	if h := get(t, c, "one"); h.Status.Phase != v1alpha1.HostReleasing || h.Status.ClaimedBy != nil {
		t.Errorf("a host with a node on it: %s", h.Status.Phase)
	}
	two := get(t, c, "two")
	if two.Status.Phase != v1alpha1.HostAvailable {
		t.Errorf("a host that was never touched: %s", two.Status.Phase)
	}
	if left, _ := hostrecord.LoadInstall(ctx, c, two); left != nil {
		t.Error("bootstrap data was left behind")
	}
	if done, err := d.Delete(ctx, node(t, "m1", `{}`)); !done || err != nil {
		t.Errorf("a second delete: %v %v", done, err)
	}
}

func TestDriverReplacesStaleData(t *testing.T) {
	ctx := t.Context()
	c := cluster(t, freeHost("one", 8, "32Gi", nil))
	d := NewDriver(c, c, Options{})
	if _, err := d.Ensure(ctx, node(t, "m1", `{}`)); err != nil {
		t.Fatal(err)
	}
	h := get(t, c, "one")
	first, _ := hostrecord.LoadInstall(ctx, c, h)
	h.Spec.Hostname = "rack-1"
	if err := c.Update(ctx, h); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Ensure(ctx, node(t, "m1", `{}`)); err != nil {
		t.Fatal(err)
	}
	second, _ := hostrecord.LoadInstall(ctx, c, h)
	if first.Task == second.Task || string(first.Ignition) == string(second.Ignition) {
		t.Error("the new hostname did not reach the node")
	}
	if err := hostrecord.TakeInstall(ctx, c, h, first.Task); !errors.Is(err, hostrecord.ErrTaken) {
		t.Errorf("data that was replaced must not be taken: %v", err)
	}
}

func TestDriverRefusesWrongParameters(t *testing.T) {
	c := cluster(t, freeHost("one", 8, "32Gi", nil))
	d := NewDriver(c, c, Options{})
	for _, p := range []string{`{"minMemory":"lots"}`, `{"sshUser":"root; x"}`, `[]`} {
		if s, err := d.Ensure(t.Context(), node(t, "m1", p)); err != nil || !s.Failed {
			t.Errorf("%s: %+v, %v", p, s, err)
		}
	}
	m := node(t, "m1", `{}`)
	m.KubernetesVersion = "latest"
	if s, _ := d.Ensure(t.Context(), m); !s.Failed || get(t, c, "one").Status.ClaimedBy != nil {
		t.Errorf("a host was taken for a node that cannot be made: %+v", s)
	}
}

// fakeBMC writes down what it was asked.
type fakeBMC struct {
	asked []string
	iso   string
	err   error
}

func (b *fakeBMC) do(what string) error { b.asked = append(b.asked, what); return b.err }

func (b *fakeBMC) PoweredOn(context.Context) (bool, error) { return true, nil }
func (b *fakeBMC) On(context.Context) error                { return b.do("on") }
func (b *fakeBMC) Off(context.Context) error               { return b.do("off") }
func (b *fakeBMC) Reset(context.Context) error             { return b.do("reset") }
func (b *fakeBMC) Eject(context.Context) error             { return b.do("eject") }
func (b *fakeBMC) BootISO(_ context.Context, iso string) error {
	b.iso = iso
	// The name of the start is different every time.
	return b.do("boot " + iso[:strings.LastIndex(iso, "/")])
}
func (b *fakeBMC) String() string { return strings.Join(b.asked, ", ") }

func hostController(c client.Client, b *fakeBMC) *hostReconciler {
	return &hostReconciler{client: c, live: c, namespace: ns, now: time.Now,
		dial: func(address, user, password string, _ bool) (controller, error) {
			if user != "admin" || password != "secret" {
				return nil, errors.New("wrong password")
			}
			return b, nil
		}}
}

func reconcileHost(t *testing.T, r *hostReconciler, name string) {
	t.Helper()
	if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKey{Namespace: ns, Name: name}}); err != nil {
		t.Fatal(err)
	}
}

// Cloister switches off, resets and erases no machine that is a node of the cluster it runs on, or becomes one.
func TestPowerOfAK4allNode(t *testing.T) {
	for _, step := range []v1alpha1.K4allStep{v1alpha1.K4allAccepted, v1alpha1.K4allInstalling, v1alpha1.K4allInstalled, v1alpha1.K4allJoined, v1alpha1.K4allFailed} {
		for what, done := range map[string]string{"off": "off", "reset": "reset", "boot-media": "boot ", "on": "on"} {
			h := freeHost("one", 8, "32Gi", func(h *v1alpha1.Host) {
				h.Spec.Approved = false
				h.Spec.BMC = &v1alpha1.BMCSpec{Address: "https://bmc/redfish/v1/Systems/1", CredentialsSecretName: "bmc"}
				h.Annotations = map[string]string{AnnotationPower: what}
				hoststate.TakeForK4all(h, "one", "uid", "v2.8.6", time.Now())
				h.Status.K4all.Step = step
			})
			c, b := cluster(t, append(bmcObjects(), h)...), &fakeBMC{}
			reconcileHost(t, hostController(c, b), "one")
			h = get(t, c, "one")
			allowed := what == "on" || step == v1alpha1.K4allFailed
			if did := strings.Contains(b.String(), done); did != allowed {
				t.Errorf("%s at %s: the controller did %q", what, step, b)
			}
			said := meta.FindStatusCondition(h.Status.Conditions, hoststate.ConditionBMC)
			if !allowed && (said == nil || !strings.Contains(said.Message, "the cluster that Cloister runs on")) {
				t.Errorf("%s at %s: nobody says why: %+v", what, step, said)
			}
			if h.Annotations[AnnotationPower] != "" || !allowed && h.Annotations[annotationMediaInDrive] != "" {
				t.Errorf("%s at %s: annotations %v", what, step, h.Annotations)
			}
		}
	}
}

func bmcObjects() []client.Object {
	config := &v1alpha1.CloisterConfig{ObjectMeta: metav1.ObjectMeta{Name: v1alpha1.ConfigName}, Spec: v1alpha1.CloisterConfigSpec{NodeAddress: "192.0.2.1"}}
	ready := func(name, arch string) *v1alpha1.BootMedia {
		return &v1alpha1.BootMedia{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, CreationTimestamp: metav1.Now()}, Spec: v1alpha1.BootMediaSpec{Architecture: arch},
			Status: v1alpha1.BootMediaStatus{Conditions: []metav1.Condition{{Type: media.ConditionImageReady, Status: metav1.ConditionTrue, Reason: media.ReasonReady}}},
		}
	}
	return []client.Object{
		config, ready("arm", "aarch64"), ready("rack", "x86_64"),
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "bmc"}, Data: map[string][]byte{"username": []byte("admin"), "password": []byte("secret")}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: signedurl.SecretName}, Data: map[string][]byte{signedurl.SecretKey: make([]byte, 32)}},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: address.ServiceName}, Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "https", NodePort: 30443}}}},
	}
}

func TestPowerRequests(t *testing.T) {
	for what, want := range map[string]string{
		"on": "on", "off": "off", "reset": "reset", "boot-media": "boot https://192.0.2.1:30443/start/rack/one", "explode": "",
	} {
		t.Run(what, func(t *testing.T) {
			h := freeHost("one", 8, "32Gi", func(h *v1alpha1.Host) {
				h.Annotations = map[string]string{AnnotationPower: what}
				h.Spec.BMC = &v1alpha1.BMCSpec{Address: "https://bmc/redfish/v1/Systems/1", CredentialsSecretName: "bmc"}
			})
			c, b := cluster(t, append(bmcObjects(), h)...), &fakeBMC{}
			r := hostController(c, b)
			reconcileHost(t, r, "one")
			reconcileHost(t, r, "one")
			got := get(t, c, "one")
			if b.String() != want {
				t.Errorf("asked %q, want %q once", b, want)
			}
			if _, left := got.Annotations[AnnotationPower]; left {
				t.Error("the request is still there")
			}
			if ready := meta.IsStatusConditionTrue(got.Status.Conditions, hoststate.ConditionBMC); ready != (want != "") {
				t.Errorf("conditions %+v", got.Status.Conditions)
			}
			if got.Status.PoweredOn == nil || !*got.Status.PoweredOn {
				t.Error("the power state is missing")
			}
		})
	}
}

func TestReleasedHostStartsFromTheMediaOnce(t *testing.T) {
	old := metav1.NewTime(time.Now().Add(-time.Hour))
	h := freeHost("one", 8, "32Gi", func(h *v1alpha1.Host) {
		h.Spec.BMC = &v1alpha1.BMCSpec{Address: "https://bmc/redfish/v1/Systems/1", CredentialsSecretName: "bmc"}
		hoststate.Claim(h, v1alpha1.HostClaim{Cluster: "demo", Namespace: "cloister-demo", Machine: "m1"})
		hoststate.Installing(h, "sda")
		hoststate.Written(h)
		hoststate.Suspend(h)
		hoststate.Release(h)
		h.Status.LastSeen = &old
	})
	// Nobody had approved this one when it was given back.
	stopped := h.DeepCopy()
	stopped.Name, stopped.Annotations = "two", nil
	c, b := cluster(t, append(bmcObjects(), h, stopped)...), &fakeBMC{}
	r := hostController(c, b)
	for range 3 {
		reconcileHost(t, r, "one")
		reconcileHost(t, r, "two")
	}
	if b.String() != "boot https://192.0.2.1:30443/start/rack/one" {
		t.Errorf("asked %q: one start for the host that was approved, none for the other", b)
	}
	got := get(t, c, "one")
	if got.Status.Phase != v1alpha1.HostReleasing || got.Spec.Approved {
		t.Errorf("phase %s, approved %v: only the machine's enrolment gives the approval back", got.Status.Phase, got.Spec.Approved)
	}
	// The link names the start the boot server waits for, and nothing else is signed.
	record, err := hostrecord.Load(t.Context(), c, got)
	if err != nil || record.Start == nil || !record.Start.Is(record.Start.Nonce, time.Now().Add(5*time.Hour)) {
		t.Fatalf("record %+v, %v", record.Start, err)
	}
	link, err := url.Parse(b.iso)
	if err != nil || link.Path != signedurl.StartPath("rack", "one", record.Start.Nonce) {
		t.Errorf("link %s, %v", link.Path, err)
	}
	if err := signedurl.Verify(make([]byte, 32), link.Path, link.Query(), time.Now()); err != nil {
		t.Errorf("the link is not signed: %v", err)
	}
	if record, _ := hostrecord.Load(t.Context(), c, get(t, c, "two")); record.Start != nil {
		t.Error("a start was noted for a host that was not started")
	}
}

// Once the node runs from its disk, nothing of Cloister stays in the virtual drive.
func TestMediaLeavesTheDriveAfterTheInstallation(t *testing.T) {
	h := freeHost("one", 8, "32Gi", func(h *v1alpha1.Host) {
		h.Annotations = map[string]string{AnnotationPower: powerBootMedia}
		h.Spec.BMC = &v1alpha1.BMCSpec{Address: "https://bmc/redfish/v1/Systems/1", CredentialsSecretName: "bmc"}
	})
	machine := &infrav1.CloisterMachine{ObjectMeta: metav1.ObjectMeta{Namespace: "cloister-demo", Name: "m1"}}
	c, b := cluster(t, append(bmcObjects(), h, machine)...), &fakeBMC{}
	r := hostController(c, b)
	reconcileHost(t, r, "one")
	reconcileHost(t, r, "one")
	if b.String() != "boot https://192.0.2.1:30443/start/rack/one" {
		t.Fatalf("asked %q", b)
	}
	got := get(t, c, "one")
	hoststate.Claim(got, v1alpha1.HostClaim{Cluster: "demo", Namespace: "cloister-demo", Machine: "m1"})
	hoststate.Installing(got, "sda")
	if err := c.Status().Update(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	reconcileHost(t, r, "one")
	if b.String() != "boot https://192.0.2.1:30443/start/rack/one" {
		t.Fatalf("the media left while the live system still ran from it: %q", b)
	}
	got = get(t, c, "one")
	hoststate.Written(got)
	if err := c.Status().Update(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	// A controller that fails is asked again; one that did it is left alone.
	b.err = errors.New("busy")
	reconcileHost(t, r, "one")
	if c := meta.FindStatusCondition(get(t, c, "one").Status.Conditions, hoststate.ConditionBMC); c.Status != metav1.ConditionFalse || !strings.Contains(c.Message, "take the boot media out") {
		t.Errorf("condition %+v", c)
	}
	b.err = nil
	for range 3 {
		reconcileHost(t, r, "one")
	}
	if b.String() != "boot https://192.0.2.1:30443/start/rack/one, eject, eject" {
		t.Errorf("asked %q", b)
	}
	if !meta.IsStatusConditionTrue(get(t, c, "one").Status.Conditions, hoststate.ConditionBMC) {
		t.Error("the failure stays in the status after the media is out")
	}
}

// The machine still runs its node when its pool gives it back: the approval must end before anybody sees it free.
func TestReleaseSuspendsTheApproval(t *testing.T) {
	ctx := t.Context()
	c := cluster(t, freeHost("used", 8, "32Gi", nil), freeHost("untouched", 16, "64Gi", nil))
	d := NewDriver(c, c, Options{})
	for _, m := range []string{"m1", "m2"} {
		if _, err := d.Ensure(ctx, node(t, m, `{}`)); err != nil {
			t.Fatal(err)
		}
	}
	used := get(t, c, "used")
	hoststate.Installing(used, "sda")
	if err := c.Status().Update(ctx, used); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"m1", "m2"} {
		if done, err := d.Delete(ctx, node(t, m, `{}`)); !done || err != nil {
			t.Fatalf("delete %s: %v %v", m, done, err)
		}
	}
	used = get(t, c, "used")
	if used.Spec.Approved || used.Annotations[hoststate.AnnotationApprovedFor] != hoststate.ClusterKey(claimOf(node(t, "m1", `{}`))) {
		t.Errorf("a host that got a node's data: approved %v, kept for %q", used.Spec.Approved, used.Annotations[hoststate.AnnotationApprovedFor])
	}
	if h := get(t, c, "untouched"); !h.Spec.Approved || len(h.Annotations) != 0 {
		t.Errorf("a host that got nothing lost its approval: %+v", h.Spec)
	}

	// The same happens when the machine object vanished and the host controller takes the host back.
	lost := freeHost("lost", 8, "32Gi", func(h *v1alpha1.Host) {
		hoststate.Claim(h, v1alpha1.HostClaim{Cluster: "demo", Namespace: "cloister-demo", Machine: "gone"})
		hoststate.Installing(h, "sda")
		hoststate.Written(h)
	})
	status := *lost.Status.DeepCopy()
	if err := c.Create(ctx, lost); err != nil {
		t.Fatal(err)
	}
	lost.Status = status
	if err := c.Status().Update(ctx, lost); err != nil {
		t.Fatal(err)
	}
	r := hostController(c, &fakeBMC{})
	reconcileHost(t, r, "lost")
	if h := get(t, c, "lost"); h.Spec.Approved || h.Annotations[hoststate.AnnotationApprovedFor] != "cloister-demo/demo" || h.Status.ClaimedBy != nil {
		t.Errorf("approved %v, kept for %q, claim %v", h.Spec.Approved, h.Annotations[hoststate.AnnotationApprovedFor], h.Status.ClaimedBy)
	}

	// A person approves it again: what the release left goes away.
	h := get(t, c, "lost")
	h.Spec.Approved = true
	if err := c.Update(ctx, h); err != nil {
		t.Fatal(err)
	}
	reconcileHost(t, r, "lost")
	if h := get(t, c, "lost"); !h.Spec.Approved || len(h.Annotations) != 0 {
		t.Errorf("after a new approval: %+v %v", h.Spec, h.Annotations)
	}
}

func TestHostFollowsItsMachine(t *testing.T) {
	owner := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "cluster.x-k8s.io/v1beta2", "kind": "Machine",
		"metadata": map[string]any{"name": "m1-owner", "namespace": "cloister-demo"},
		"status":   map[string]any{"nodeRef": map[string]any{"name": "one"}},
	}}
	machine := &infrav1.CloisterMachine{ObjectMeta: metav1.ObjectMeta{Namespace: "cloister-demo", Name: "m1",
		OwnerReferences: []metav1.OwnerReference{{APIVersion: "cluster.x-k8s.io/v1beta2", Kind: "Machine", Name: "m1-owner", UID: "u"}}}}
	claimed := func(name, machine string) *v1alpha1.Host {
		return freeHost(name, 8, "32Gi", func(h *v1alpha1.Host) {
			hoststate.Claim(h, v1alpha1.HostClaim{Cluster: "demo", Pool: "racks", Namespace: "cloister-demo", Machine: machine})
			hoststate.Installing(h, "sda")
			hoststate.Written(h)
		})
	}
	c := cluster(t, machine, claimed("one", "m1"), claimed("lost", "gone"))
	if err := c.Create(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	r := hostController(c, &fakeBMC{})
	reconcileHost(t, r, "one")
	reconcileHost(t, r, "lost")
	if h := get(t, c, "one"); h.Status.Phase != v1alpha1.HostJoined || !strings.Contains(h.Status.Message, "one") {
		t.Errorf("%s: %s", h.Status.Phase, h.Status.Message)
	}
	if h := get(t, c, "lost"); h.Status.ClaimedBy != nil || h.Status.Phase != v1alpha1.HostReleasing {
		t.Errorf("a host whose machine is gone: %s", h.Status.Phase)
	}

	// A host in use stays until its pool gave it back.
	if err := c.Delete(t.Context(), get(t, c, "one")); err != nil {
		t.Fatal(err)
	}
	reconcileHost(t, r, "one")
	h := get(t, c, "one")
	if !strings.Contains(h.Status.Message, "Scale down the pool racks") {
		t.Errorf("message %q", h.Status.Message)
	}
	h.Status.ClaimedBy = nil
	if err := c.Status().Update(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	reconcileHost(t, r, "one")
	if err := c.Get(t.Context(), client.ObjectKeyFromObject(h), h); err == nil {
		t.Error("the host is still there")
	}
}

func TestBootMediaStatus(t *testing.T) {
	objects := append(bmcObjects(), freeHost("one", 8, "32Gi", func(h *v1alpha1.Host) { h.Status.BootMedia = "rack" }))
	c := cluster(t, objects...)
	now := time.Now()
	r := &mediaReconciler{client: c, namespace: ns, now: func() time.Time { return now }}
	look := func() (*v1alpha1.BootMedia, ctrl.Result) {
		t.Helper()
		res, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKey{Namespace: ns, Name: "rack"}})
		if err != nil {
			t.Fatal(err)
		}
		m := &v1alpha1.BootMedia{}
		if err := c.Get(t.Context(), client.ObjectKey{Namespace: ns, Name: "rack"}, m); err != nil {
			t.Fatal(err)
		}
		return m, res
	}
	m, res := look()
	if m.Status.Phase != media.PhaseReady || m.Status.Hosts != 1 || m.Status.ExpiresAt == nil || res.RequeueAfter < 167*time.Hour || len(m.Status.Conditions) != 1 {
		t.Errorf("%+v, again in %s", m.Status, res.RequeueAfter)
	}
	now = now.Add(169 * time.Hour)
	if m, _ := look(); m.Status.Phase != media.PhaseExpired {
		t.Errorf("phase %s", m.Status.Phase)
	}
	fresh := &v1alpha1.BootMedia{}
	if err := c.Get(t.Context(), client.ObjectKeyFromObject(m), fresh); err != nil {
		t.Fatal(err)
	}
	fresh.Spec.Revoked = true
	if err := c.Update(t.Context(), fresh); err != nil {
		t.Fatal(err)
	}
	if m, _ := look(); m.Status.Phase != media.PhaseRevoked {
		t.Errorf("phase %s", m.Status.Phase)
	}
}

// Without hosted clusters nobody can say whether the machine of a claim is still there: the host is not taken back.
func TestClaimsRestWithoutHostedClusters(t *testing.T) {
	for off, want := range map[bool]bool{false: false, true: true} {
		c := cluster(t, freeHost("a", 4, "8Gi", func(h *v1alpha1.Host) {
			h.Status.ClaimedBy = &v1alpha1.HostClaim{Cluster: "demo", Pool: "racks", Namespace: "cloister-demo", Machine: "racks-1"}
		}))
		r := hostController(c, &fakeBMC{})
		r.claimsRest = off
		reconcileHost(t, r, "a")
		h := &v1alpha1.Host{}
		if err := c.Get(t.Context(), client.ObjectKey{Namespace: ns, Name: "a"}, h); err != nil {
			t.Fatal(err)
		}
		if claimed := h.Status.ClaimedBy != nil; claimed != want {
			t.Errorf("hosted clusters off: %t, still claimed: %t", off, claimed)
		}
	}
}
