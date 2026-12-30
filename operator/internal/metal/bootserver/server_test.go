package bootserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/address"
	"github.com/kalik1/cloister/operator/internal/metal/enrol"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

const ns = "cloister-system"

// lab is a boot server over a fake cluster, with a clock the test moves.
type lab struct {
	t      *testing.T
	s      *server
	https  *httptest.Server
	http   *httptest.Server
	clock  time.Time
	client client.Client
}

func newLab(t *testing.T, objects ...client.Object) *lab {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := k4allv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	l := &lab{t: t, clock: time.Now().Truncate(time.Second)}
	config := &v1alpha1.CloisterConfig{ObjectMeta: metav1.ObjectMeta{Name: v1alpha1.ConfigName}}
	config.Spec.NodeAddress = "192.0.2.1"
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: address.ServiceName}, Spec: corev1.ServiceSpec{
		Ports: []corev1.ServicePort{{Name: "https", NodePort: 30443}, {Name: "http", NodePort: 30080}},
	}}
	l.client = fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(append(objects, config, service)...).
		WithStatusSubresource(&v1alpha1.Host{}, &v1alpha1.BootMedia{}, &k4allv1.NodeApproval{}).Build()
	agents := t.TempDir()
	if err := os.WriteFile(filepath.Join(agents, "cloister-linux-amd64"), []byte("agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	l.s = newServer(Options{Client: l.client, DataDir: t.TempDir(), AgentsDir: agents, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	l.s.now = func() time.Time { return l.clock }
	if err := l.s.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	l.https, l.http = httptest.NewServer(l.s.httpsHandler()), httptest.NewServer(l.s.httpHandler())
	t.Cleanup(l.https.Close)
	t.Cleanup(l.http.Close)
	return l
}

func bootMedia(name string, change func(*v1alpha1.BootMedia)) *v1alpha1.BootMedia {
	m := &v1alpha1.BootMedia{ObjectMeta: metav1.ObjectMeta{
		Namespace: ns, Name: name, UID: types.UID("uid-" + name), CreationTimestamp: metav1.Now(), Generation: 1,
	}}
	if change != nil {
		change(m)
	}
	return m
}

func machine(n int) v1alpha1.HostInventory {
	return v1alpha1.HostInventory{
		SystemUUID: fmt.Sprintf("uuid-%d", n), SerialNumber: "To be filled by O.E.M.", Architecture: "amd64", CPUs: 8,
		Memory: resource.MustParse("32Gi"), Firmware: "UEFI",
		Disks: []v1alpha1.HostDisk{
			{Name: "sda", ByID: "/dev/disk/by-id/ata-A", Size: resource.MustParse("500G")},
			{Name: "sdb", ByID: "/dev/disk/by-id/ata-B", Size: resource.MustParse("900G"), HasData: true},
		},
		NICs: []v1alpha1.HostNIC{{Name: "eno1", MAC: fmt.Sprintf("52:54:00:00:00:%02x", n), Addresses: []string{"192.0.2.20"}}},
	}
}

func (l *lab) token(m string) string {
	return enrol.MediaToken(l.s.live.Load().enrolmentKey, m, "uid-"+m)
}

func (l *lab) ticket(m string) string {
	return enrol.NewTicket(l.s.live.Load().enrolmentKey, m, "uid-"+m, l.clock)
}

// call posts to the agent API and decodes the answer; it returns the status code and the raw body.
func (l *lab) call(path, bearer string, in, out any) (int, string) {
	l.t.Helper()
	b, err := json.Marshal(in)
	if err != nil {
		l.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, l.https.URL+path, bytes.NewReader(b))
	if err != nil {
		l.t.Fatal(err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK && out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			l.t.Fatal(err)
		}
	}
	return resp.StatusCode, string(body)
}

func (l *lab) enrol(token string, inventory v1alpha1.HostInventory) (string, string) {
	l.t.Helper()
	var r protocol.EnrolResponse
	if code, body := l.call(protocol.PathEnrol, "", protocol.EnrolRequest{Token: token, Inventory: inventory}, &r); code != http.StatusOK {
		l.t.Fatalf("enrol: %d %s", code, body)
	}
	return r.Host, enrol.Bearer(r.Host, r.Credential)
}

func (l *lab) report(bearer string, r protocol.Report) protocol.Instruction {
	l.t.Helper()
	var out protocol.Instruction
	if code, body := l.call(protocol.PathReport, bearer, r, &out); code != http.StatusOK {
		l.t.Fatalf("report: %d %s", code, body)
	}
	return out
}

func (l *lab) host(name string) *v1alpha1.Host {
	l.t.Helper()
	h := &v1alpha1.Host{}
	if err := l.client.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: name}, h); err != nil {
		l.t.Fatal(err)
	}
	return h
}

func (l *lab) approve(name string, yes bool) {
	l.t.Helper()
	h := l.host(name)
	h.Spec.Approved = yes
	hoststate.Settle(h) // the host controller does that a moment after the person
	if err := l.client.Update(context.Background(), h); err != nil {
		l.t.Fatal(err)
	}
}

// claim does what the metal driver does, for a machine of the cluster demo.
func (l *lab) claim(name, machine string) { l.claimFor(name, machine, "demo") }

// claimFor claims without asking whether the cluster may have the host: the boot server has to know that itself.
func (l *lab) claimFor(name, machine, cluster string) {
	l.t.Helper()
	ctx := context.Background()
	h := l.host(name)
	c := v1alpha1.HostClaim{Cluster: cluster, Pool: "metal", Namespace: "cloister-" + cluster, Machine: machine}
	hoststate.Claim(h, c)
	if err := l.client.Status().Update(ctx, h); err != nil {
		l.t.Fatal(err)
	}
	err := hostrecord.SaveInstall(ctx, l.client, h, hostrecord.Install{Task: "task-" + machine, Claim: c, Ignition: []byte(`{"secret":"join-` + machine + `"}`)})
	if err != nil {
		l.t.Fatal(err)
	}
}

// release does what the metal driver does: first the approval, then the claim.
func (l *lab) release(name string) {
	l.t.Helper()
	h := l.host(name)
	if hoststate.Suspend(h) {
		if err := l.client.Update(context.Background(), h); err != nil {
			l.t.Fatal(err)
		}
		h = l.host(name)
	}
	hoststate.Release(h)
	if err := l.client.Status().Update(context.Background(), h); err != nil {
		l.t.Fatal(err)
	}
}

// start does what the host controller does before it starts a machine through its BMC, and returns the token of
// that start's ISO.
func (l *lab) start(name, m string) string {
	l.t.Helper()
	nonce := enrol.NewNonce()
	err := hostrecord.Change(context.Background(), l.client, l.host(name), func(r *hostrecord.Record) {
		r.Start = &hostrecord.Start{Nonce: nonce, Expires: l.clock.Add(6 * time.Hour)}
	})
	if err != nil {
		l.t.Fatal(err)
	}
	return enrol.StartToken(l.s.live.Load().enrolmentKey, m, "uid-"+m, name, nonce)
}

func (l *lab) get(server *httptest.Server, path string, header map[string]string) (*http.Response, string) {
	l.t.Helper()
	req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
	if err != nil {
		l.t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func (l *lab) link(path string) string {
	l.t.Helper()
	u, err := signedurl.Sign(l.s.live.Load().signingKey, "https://x", path, l.clock.Add(time.Minute))
	if err != nil {
		l.t.Fatal(err)
	}
	p, err := url.Parse(u)
	if err != nil {
		l.t.Fatal(err)
	}
	return p.RequestURI()
}

func TestDownloadsNeedASignedLink(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil), bootMedia("old", func(m *v1alpha1.BootMedia) {
		m.Spec.ExpiresAt = &metav1.Time{Time: time.Now().Add(-time.Hour)}
	}), bootMedia("gone", func(m *v1alpha1.BootMedia) { m.Spec.Revoked = true }))

	for name, c := range map[string]struct {
		server *httptest.Server
		path   string
		want   int
	}{
		"no signature":                 {l.https, "/media/rack.iso", http.StatusForbidden},
		"another media's signature":    {l.https, strings.Replace(l.link("/media/gone.iso"), "gone", "rack", 1), http.StatusForbidden},
		"good, image not there yet":    {l.https, l.link("/media/rack.iso"), http.StatusServiceUnavailable},
		"expired media":                {l.https, l.link("/media/old.iso"), http.StatusGone},
		"revoked media":                {l.https, l.link("/media/gone.iso"), http.StatusGone},
		"one start, no signature":      {l.https, "/start/rack/host-1/abc.iso", http.StatusForbidden},
		"one start, another's link":    {l.https, strings.Replace(l.link("/start/rack/host-1/abc.iso"), "host-1", "host-2", 1), http.StatusForbidden},
		"one start, image not there":   {l.https, l.link("/start/rack/host-1/abc.iso"), http.StatusServiceUnavailable},
		"one start, revoked media":     {l.https, l.link("/start/gone/host-1/abc.iso"), http.StatusGone},
		"one start, not on plain HTTP": {l.http, l.link("/start/rack/host-1/abc.iso"), http.StatusNotFound},
		"the ISO is not on plain HTTP": {l.http, l.link("/media/rack.iso"), http.StatusNotFound},
		"PXE config without signature": {l.http, "/pxe/rack/config.ign", http.StatusForbidden},
		"the agent API is not on HTTP": {l.http, protocol.PathEnrol, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			if resp, body := l.get(c.server, c.path, nil); resp.StatusCode != c.want {
				t.Errorf("got %d (%s), want %d", resp.StatusCode, strings.TrimSpace(body), c.want)
			}
		})
	}
}

// What goes over plain HTTP must not hold the media's token.
func TestPXEConfigHoldsNoMediaToken(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	_, body := l.get(l.http, l.link("/pxe/rack/config.ign"), nil)
	var c struct {
		Storage struct {
			Files []struct {
				Path     string
				Contents struct{ Source string }
			}
		}
	}
	if err := json.Unmarshal([]byte(body), &c); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range c.Storage.Files {
		if f.Path != protocol.AgentConfigPath {
			continue
		}
		found = true
		raw := decode(t, f.Contents.Source)
		var a protocol.AgentConfig
		if err := json.Unmarshal(raw, &a); err != nil {
			t.Fatal(err)
		}
		token, err := enrol.Parse(a.Token)
		if err != nil || token.Kind != enrol.KindTicket {
			t.Errorf("the config holds a token of kind %q (%v)", token.Kind, err)
		}
		if strings.Contains(string(raw), l.token("rack")) {
			t.Error("the media's token went over plain HTTP")
		}
	}
	if !found {
		t.Error("the agent's settings are missing")
	}
}

func TestRealISODownload(t *testing.T) {
	iso := os.Getenv("CLOISTER_TEST_ISO")
	if iso == "" {
		t.Skip("CLOISTER_TEST_ISO is not set")
	}
	l := newLab(t, bootMedia("rack", func(m *v1alpha1.BootMedia) { m.Spec.KernelArguments = []string{"console=ttyS0"} }))
	dir := filepath.Join(l.s.DataDir, "x86_64")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(iso, filepath.Join(dir, "45.0.0.iso")); err != nil {
		t.Fatal(err)
	}
	l.s.cache.StreamsURL = l.http.URL + "/none/" // Fedora does not answer: the file that is there is taken
	if err := l.s.syncImages(context.Background(), l.s.live.Load()); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(iso)
	if err != nil {
		t.Fatal(err)
	}
	m := &v1alpha1.BootMedia{}
	if err := l.client.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: "rack"}, m); err != nil {
		t.Fatal(err)
	}
	if m.Status.Size != st.Size() || m.Status.OSVersion != "45.0.0" || m.Status.PXEURL != "http://192.0.2.1:30080/pxe/rack/boot.ipxe" || len(m.Status.Conditions) != 1 || m.Status.Conditions[0].Status != "True" {
		t.Errorf("status %+v", m.Status)
	}
	resp, _ := l.get(l.https, l.link("/media/rack.iso"), map[string]string{"Range": "bytes=32769-32773"})
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes 32769-32773/%d", st.Size()) {
		t.Errorf("range: %d %s", resp.StatusCode, resp.Header.Get("Content-Range"))
	}
	resp, script := l.get(l.http, l.link("/pxe/rack/boot.ipxe"), nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(script, "#!ipxe\n") || !strings.Contains(script, "console=ttyS0") || strings.Contains(script, "cloister.media.") {
		t.Errorf("script %d:\n%s", resp.StatusCode, script)
	}
}

// startTokenOf signs a token for a start the host's record may know nothing of.
func startTokenOf(l *lab, host, nonce string) string {
	return enrol.StartToken(l.s.live.Load().enrolmentKey, "rack", "uid-rack", host, nonce)
}
