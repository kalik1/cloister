package bootserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/installerfiles"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

const (
	joinData = "join-data-of-this-cluster"
	diskA    = "/dev/disk/by-id/ata-A"
)

func kickstart(words ...string) []byte {
	if words == nil {
		words = []string{"@CLOISTER_URL@", "@CLOISTER_CA@", "@CLOISTER_TOKEN@"}
	}
	return []byte("text --non-interactive\n# " + joinData + "\nurl=" + strings.Join(words, "\nx=") + "\n")
}

// k4allLab is a lab with a machine that waits, a release of k4all to fetch, and the approval's controller.
type k4allLab struct {
	*lab
	host string
	me   string
	// source is what the approvals name.
	source k4allv1.InstallerSource
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func newK4allLab(t *testing.T, change func(*v1alpha1.BootMedia)) *k4allLab {
	t.Helper()
	l := &k4allLab{lab: newLab(t, bootMedia("rack", change))}
	files, list := map[string][]byte{}, []map[string]any{}
	for _, place := range []string{"images/pxeboot/vmlinuz", "images/pxeboot/initrd.img", "images/install.img", "images/product.img", "images/k4all_updates.img"} {
		name, content := "k4all-installer-v2.8.6-x86_64-"+place[strings.LastIndex(place, "/")+1:], []byte("content of "+place)
		files[name] = content
		list = append(list, map[string]any{"name": name, "architecture": "x86_64", "path": place, "size": len(content), "sha256": sum(content)})
	}
	raw, err := json.Marshal(map[string]any{"schema": 1, "release": "v2.8.6", "files": list})
	if err != nil {
		t.Fatal(err)
	}
	files["installer-files.json"] = raw
	release := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content, ok := files[strings.TrimPrefix(r.URL.Path, "/v2.8.6/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
	}))
	t.Cleanup(release.Close)
	l.source = k4allv1.InstallerSource{Release: "v2.8.6", ListURL: release.URL + "/v2.8.6/installer-files.json", ListSHA256: sum(raw)}
	l.host, l.me = l.enrol(l.token("rack"), k4allMachine())
	return l
}

func k4allMachine() v1alpha1.HostInventory {
	m := machine(1)
	m.Disks[0].Serial = "SERIAL-A"
	return m
}

// request does what k4all's operator does for a request of an administrator who looked at the host.
func (l *k4allLab) request(name string, change func(*k4allv1.NodeApproval)) {
	l.t.Helper()
	h, size := l.lab.host(l.host), resource.MustParse("500G")
	a := &k4allv1.NodeApproval{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, UID: types.UID("uid-of-" + name), Generation: 1},
		Spec: k4allv1.NodeApprovalSpec{
			HostName: l.host, Start: h.Status.Start, Installer: l.source, KickstartSecretName: name,
			Disk:      k4allv1.ApprovedDisk{Path: diskA, Serial: "SERIAL-A", Bytes: size.Value()},
			ExpiresAt: metav1.NewTime(l.clock.Add(time.Hour)),
		},
	}
	if change != nil {
		change(a)
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}, Data: map[string][]byte{"kickstart": kickstart()}}
	for _, o := range []client.Object{secret, a} {
		if err := l.client.Create(context.Background(), o); client.IgnoreAlreadyExists(err) != nil {
			l.t.Fatal(err)
		}
	}
	l.reconcile(name)
}

func (l *k4allLab) reconcile(name string) {
	l.t.Helper()
	r := metal.NewApprovalReconciler(l.client, l.client, ns, l.s.now)
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: ns, Name: name}}); err != nil {
		l.t.Fatal(err)
	}
}

func (l *k4allLab) approval(name string) *k4allv1.NodeApproval {
	l.t.Helper()
	a := &k4allv1.NodeApproval{}
	if err := l.client.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: name}, a); err != nil {
		l.t.Fatal(err)
	}
	return a
}

// offered brings the machine to the point where it is told to start the installer, and returns the task.
func (l *k4allLab) offered(name string) string {
	l.t.Helper()
	l.request(name, nil)
	if a := l.approval(name); a.Status.Phase != k4allv1.ApprovalAccepted {
		l.t.Fatalf("the approval is %s: %s", a.Status.Phase, a.Status.Message)
	}
	if err := l.s.syncInstallers(context.Background()); err != nil {
		l.t.Fatal(err)
	}
	got := l.report(l.me, protocol.Report{})
	if got.Action != protocol.ActionInstaller || got.Task == "" {
		l.t.Fatalf("got %+v; %+v", got, l.approval(name).Status)
	}
	return got.Task
}

// fetched goes on until the machine has its kickstart, and returns the installer's token.
func (l *k4allLab) fetched(name string) (task, token string) {
	l.t.Helper()
	task = l.offered(name)
	var data protocol.InstallerData
	if code, body := l.call(protocol.PathInstallerData, l.me, protocol.InstallRequest{Task: task}, &data); code != http.StatusOK {
		l.t.Fatalf("data: %d %s", code, body)
	}
	lines := strings.Split(strings.TrimSpace(string(data.Kickstart)), "\n")
	return task, strings.TrimPrefix(lines[len(lines)-1], "x=")
}

func (l *k4allLab) say(token, event, text string) int {
	l.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, l.https.URL+protocol.PathInstallerReport+event, strings.NewReader(text))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func (l *k4allLab) holds() bool {
	l.t.Helper()
	in, err := hostrecord.LoadInstall(context.Background(), l.client, l.lab.host(l.host))
	if err != nil {
		l.t.Fatal(err)
	}
	return in != nil
}

// The whole way of a machine: approved, given its kickstart once, installed, joined, and sent on to its disk later.
func TestMachineBecomesANodeOfTheK4allCluster(t *testing.T) {
	l := newK4allLab(t, nil)
	task := l.offered("one")
	if h := l.lab.host(l.host); h.Status.Phase != v1alpha1.HostClaimed || h.Spec.Approved || h.Status.ClaimedBy != nil {
		t.Fatalf("a kept host: %s, approved %v", h.Status.Phase, h.Spec.Approved)
	}

	var plan protocol.Installer
	code, body := l.call(protocol.PathInstaller, l.me, protocol.InstallRequest{Task: task}, &plan)
	if code != http.StatusOK || strings.Contains(body, joinData) {
		t.Fatalf("plan: %d %s", code, body)
	}
	if plan.Disk.Path != diskA || plan.Disk.Serial != "SERIAL-A" || plan.Kernel.SHA256 != sum([]byte("content of images/pxeboot/vmlinuz")) {
		t.Errorf("plan %+v", plan)
	}
	if resp, body := l.get(l.https, plan.Initrd.Path, nil); resp.StatusCode != http.StatusOK || body != "content of images/pxeboot/initrd.img" {
		t.Errorf("the initrd: %d %q", resp.StatusCode, body)
	}
	stage2, _ := strings.CutPrefix(plan.Arguments[0], "inst.stage2=https://192.0.2.1:30443")
	if resp, body := l.get(l.https, stage2+"images/install.img", nil); resp.StatusCode != http.StatusOK || body != "content of images/install.img" {
		t.Errorf("stage 2: %d %q", resp.StatusCode, body)
	}
	if resp, body := l.get(l.https, stage2+".treeinfo", nil); resp.StatusCode != http.StatusNotFound || body == "" {
		t.Errorf("a file that is not there needs a text in the answer: %d %q", resp.StatusCode, body)
	}
	if resp, _ := l.get(l.http, plan.Kernel.Path, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("the installer goes out over plain HTTP: %d", resp.StatusCode)
	}

	var data protocol.InstallerData
	if code, body := l.call(protocol.PathInstallerData, l.me, protocol.InstallRequest{Task: task}, &data); code != http.StatusOK {
		t.Fatalf("data: %d %s", code, body)
	}
	if ks := string(data.Kickstart); !strings.Contains(ks, joinData) || strings.Contains(ks, "@CLOISTER_") || !strings.Contains(ks, "https://192.0.2.1:30443") {
		t.Errorf("kickstart %s", ks)
	}
	if code, body := l.call(protocol.PathInstallerData, l.me, protocol.InstallRequest{Task: task}, nil); code != http.StatusConflict || strings.Contains(body, joinData) {
		t.Fatalf("the kickstart went out twice: %d %s", code, body)
	}
	if l.holds() {
		t.Error("the kickstart is still kept after the machine got it")
	}
	lines := strings.Split(strings.TrimSpace(string(data.Kickstart)), "\n")
	token := strings.TrimPrefix(lines[len(lines)-1], "x=")

	if code := l.say(token, "started", ""); code != http.StatusConflict {
		t.Errorf("the installer started without the last question: %d", code)
	}
	l = newK4allLab(t, nil)
	task, token = l.fetched("one")
	l.reconcile("one")
	if a := l.approval("one"); a.Status.Phase != k4allv1.ApprovalInstalling || a.Status.FetchedAt == nil {
		t.Errorf("approval %+v", a.Status)
	}
	if code, body := l.call(protocol.PathInstallerStart, l.me, protocol.InstallRequest{Task: task}, nil); code != http.StatusOK {
		t.Fatalf("start: %d %s", code, body)
	}
	if code := l.say(token, "progress?percent=5", ""); code == http.StatusOK {
		t.Error("progress before started")
	}
	for range 2 { // the answer to the first one got lost
		if code := l.say(token, "started", ""); code != http.StatusOK {
			t.Fatalf("started: %d", code)
		}
	}
	if code := l.say(token, "progress?percent=40", "Fetching\nthe image\x1b[31m"); code != http.StatusOK {
		t.Fatalf("progress: %d", code)
	}
	if h := l.lab.host(l.host); h.Status.Phase != v1alpha1.HostInstalling || h.Status.Progress != 40 || h.Status.Message != "Fetching the image[31m" {
		t.Errorf("%s %d%% %q", h.Status.Phase, h.Status.Progress, h.Status.Message)
	}
	if code := l.say(token, "written", ""); code != http.StatusOK {
		t.Fatalf("written: %d", code)
	}
	l.reconcile("one")
	if h, a := l.lab.host(l.host), l.approval("one"); h.Status.Phase != v1alpha1.HostRebooting || !strings.Contains(h.Status.Message, "waits for its node") || a.Status.Phase != k4allv1.ApprovalInstalled {
		t.Errorf("%s %q %s", h.Status.Phase, h.Status.Message, a.Status.Phase)
	}
	if code := l.say(token, "failed", "late"); code != http.StatusConflict {
		t.Errorf("the token is good after the end: %d", code)
	}

	// k4all's operator says that the node is Ready.
	a := l.approval("one")
	meta.SetStatusCondition(&a.Status.Conditions, metav1.Condition{Type: k4allv1.ConditionNodeReady, Status: metav1.ConditionTrue, Reason: "Ready", Message: "worker-7"})
	if err := l.client.Status().Update(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	l.reconcile("one")
	if h := l.lab.host(l.host); h.Status.Phase != v1alpha1.HostJoined || !strings.Contains(h.Status.Message, "worker-7") {
		t.Errorf("%s %q", h.Status.Phase, h.Status.Message)
	}

	// The approval goes, and the stick is still in: the machine is a node, and nothing erases it.
	if err := l.client.Delete(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	l.reconcile("one")
	_, me := l.enrol(l.token("rack"), k4allMachine())
	if got := l.report(me, protocol.Report{}); got.Action != protocol.ActionBootDisk || got.Disk.ByID != diskA {
		t.Errorf("an installed machine got %+v", got)
	}
	if h := l.lab.host(l.host); h.Status.Phase != v1alpha1.HostJoined {
		t.Errorf("the host of a node became %s", h.Status.Phase)
	}
}

// Everything that takes an approval's ground away stops the machine at each of the four questions, before its disk
// is touched, and the host says why.
func TestApprovalIsCheckedAtEveryStep(t *testing.T) {
	cases := map[string]struct {
		change func(l *k4allLab)
		why    string
	}{
		"approval taken back": {func(l *k4allLab) { _ = l.client.Delete(l.t.Context(), l.approval("one")) }, "taken back"},
		"approval made again": {func(l *k4allLab) {
			a := l.approval("one")
			_ = l.client.Delete(l.t.Context(), a)
			a.ResourceVersion, a.UID = "", "another"
			if err := l.client.Create(l.t.Context(), a); err != nil {
				l.t.Fatal(err)
			}
		}, "taken back"},
		"approval ended": {func(l *k4allLab) { l.clock = l.clock.Add(time.Hour) }, "ended at"},
		"media revoked": {func(l *k4allLab) {
			l.changeMedia(func(m *v1alpha1.BootMedia) { m.Spec.Revoked = true })
		}, "revoked"},
		"media with an SSH key": {func(l *k4allLab) {
			l.changeMedia(func(m *v1alpha1.BootMedia) { m.Spec.SSHAuthorizedKeys = []string{"ssh-ed25519 A"} })
		}, "SSH key"},
		"media deleted": {func(l *k4allLab) {
			_ = l.client.Delete(l.t.Context(), &v1alpha1.BootMedia{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "rack"}})
		}, "deleted"},
		"disk gone": {func(l *k4allLab) {
			l.changeInventory(func(i *v1alpha1.HostInventory) { i.Disks = i.Disks[1:] })
		}, "is not in this machine"},
		"another disk under the same name": {func(l *k4allLab) {
			l.changeInventory(func(i *v1alpha1.HostInventory) { i.Disks[0].Serial = "SERIAL-B" })
		}, "not the disk that was approved"},
		"a disk of another size": {func(l *k4allLab) {
			l.changeInventory(func(i *v1alpha1.HostInventory) { i.Disks[0].Size = resource.MustParse("501G") })
		}, "not the disk that was approved"},
		"too little memory": {func(l *k4allLab) {
			l.changeInventory(func(i *v1alpha1.HostInventory) { i.Memory = resource.MustParse("2Gi") })
		}, "needs 4 GiB"},
		"approved for hosted clusters": {func(l *k4allLab) { l.approve(l.host, true) }, "approved for hosted clusters"},
		"taken by a pool":              {func(l *k4allLab) { l.claim(l.host, "m1") }, "belongs to the hosted cluster demo"},
	}
	for name, c := range cases {
		for _, at := range []string{"offer", "data", "start", "started"} {
			t.Run(name+"/"+at, func(t *testing.T) {
				l := newK4allLab(t, nil)
				var task, token string
				if at == "offer" || at == "data" {
					task = l.offered("one")
				} else {
					task, token = l.fetched("one")
				}
				q := protocol.InstallRequest{Task: task}
				if at == "started" {
					if code, body := l.call(protocol.PathInstallerStart, l.me, q, nil); code != http.StatusOK {
						t.Fatalf("start: %d %s", code, body)
					}
				}
				c.change(l)
				var code int
				var body string
				switch at {
				case "offer":
					if got := l.report(l.me, protocol.Report{}); got.Action != protocol.ActionWait {
						t.Errorf("the machine was told to %s", got.Action)
					}
					code, body = l.call(protocol.PathInstaller, l.me, q, nil)
				case "data":
					code, body = l.call(protocol.PathInstallerData, l.me, q, nil)
				case "start":
					code, body = l.call(protocol.PathInstallerStart, l.me, q, nil)
				case "started":
					code = l.say(token, "started", "")
				}
				if code != http.StatusConflict || strings.Contains(body, joinData) {
					t.Fatalf("got %d %s", code, body)
				}
				if body != "" && !strings.Contains(body, c.why) {
					t.Errorf("the machine reads %s", body)
				}
				if at == "start" || at == "started" {
					h := l.lab.host(l.host)
					if hoststate.K4allStep(h) != v1alpha1.K4allFailed || !strings.Contains(h.Status.Message, c.why) || !strings.Contains(h.Status.Message, "before anything was erased") {
						t.Errorf("the host says %s %q", h.Status.Phase, h.Status.Message)
					}
				}
			})
		}
	}
}

func (l *k4allLab) changeMedia(change func(*v1alpha1.BootMedia)) {
	l.t.Helper()
	m := &v1alpha1.BootMedia{}
	if err := l.client.Get(l.t.Context(), client.ObjectKey{Namespace: ns, Name: "rack"}, m); err != nil {
		l.t.Fatal(err)
	}
	change(m)
	m.Generation++ // as the API server does
	if err := l.client.Update(l.t.Context(), m); err != nil {
		l.t.Fatal(err)
	}
}

func (l *k4allLab) changeInventory(change func(*v1alpha1.HostInventory)) {
	l.t.Helper()
	h := l.lab.host(l.host)
	change(h.Status.Inventory)
	if err := l.client.Status().Update(l.t.Context(), h); err != nil {
		l.t.Fatal(err)
	}
}

func (l *k4allLab) changeHost(change func(*v1alpha1.Host)) {
	l.t.Helper()
	h := l.lab.host(l.host)
	change(h)
	if err := l.client.Update(l.t.Context(), h); err != nil {
		l.t.Fatal(err)
	}
}

// An approval that does not fit the machine keeps no host and leaves no kickstart, and says why.
func TestApprovalIsRefused(t *testing.T) {
	cases := map[string]struct {
		media  func(*v1alpha1.BootMedia)
		before func(l *k4allLab)
		change func(*k4allv1.NodeApproval)
		why    string
	}{
		"approved for hosted clusters":  {before: func(l *k4allLab) { l.approve(l.host, true) }, why: "approved for hosted clusters"},
		"media that approves by itself": {media: func(m *v1alpha1.BootMedia) { m.Spec.AutoApprove = true }, why: "approved for hosted clusters"},
		"taken by a pool":               {before: func(l *k4allLab) { l.claim(l.host, "m1") }, why: "belongs to the hosted cluster demo"},
		"reserved":                      {before: func(l *k4allLab) { l.changeHost(func(h *v1alpha1.Host) { h.Spec.ReservedFor = "demo" }) }, why: "reserved for the hosted cluster demo"},
		"maintenance":                   {before: func(l *k4allLab) { l.changeHost(func(h *v1alpha1.Host) { h.Spec.Maintenance = true }) }, why: "maintenance"},
		"kept for its old cluster": {before: func(l *k4allLab) {
			l.changeHost(func(h *v1alpha1.Host) {
				h.Annotations = map[string]string{hoststate.AnnotationApprovedFor: "cloister-demo/demo"}
			})
		}, why: "kept for the hosted cluster"},
		"another start":                    {change: func(a *k4allv1.NodeApproval) { a.Spec.Start = "0011223344556677" }, why: "started again"},
		"no start":                         {change: func(a *k4allv1.NodeApproval) { a.Spec.Start = "" }, why: "started again"},
		"off":                              {before: func(l *k4allLab) { l.clock = l.clock.Add(4 * time.Minute) }, why: "is off"},
		"another host":                     {change: func(a *k4allv1.NodeApproval) { a.Spec.HostName = "host-0" }, why: "no host host-0"},
		"no Secret":                        {change: func(a *k4allv1.NodeApproval) { a.Spec.KickstartSecretName = "none" }, why: "no Secret none"},
		"a Secret of others":               {change: func(a *k4allv1.NodeApproval) { a.Spec.KickstartSecretName = "cloister-boot-ca" }, why: "no kickstart"},
		"a disk without name":              {change: func(a *k4allv1.NodeApproval) { a.Spec.Disk.Path = "" }, why: "is not in this machine"},
		"a disk without its serial number": {change: func(a *k4allv1.NodeApproval) { a.Spec.Disk.Serial = "" }, why: "not the disk that was approved"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			l := newK4allLab(t, c.media)
			if c.before != nil {
				c.before(l)
			}
			l.request("one", c.change)
			a := l.approval("one")
			if a.Status.Phase != k4allv1.ApprovalRefused || !strings.Contains(a.Status.Message, c.why) {
				t.Errorf("%s %q", a.Status.Phase, a.Status.Message)
			}
			if h := l.lab.host(l.host); h.Status.K4all != nil {
				t.Error("the host is kept")
			}
			if name != "taken by a pool" && l.holds() {
				t.Error("a kickstart waits")
			}
		})
	}
	t.Run("a kickstart that cannot report", func(t *testing.T) {
		l := newK4allLab(t, nil)
		if err := l.client.Create(t.Context(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "one"}, Data: map[string][]byte{"kickstart": kickstart("@CLOISTER_URL@", "@CLOISTER_CA@")}}); err != nil {
			t.Fatal(err)
		}
		l.request("one", nil)
		if a := l.approval("one"); a.Status.Phase != k4allv1.ApprovalRefused || !strings.Contains(a.Status.Message, "@CLOISTER_TOKEN@") || strings.Contains(a.Status.Message, joinData) {
			t.Errorf("%s %q", a.Status.Phase, a.Status.Message)
		}
	})
}

// Until the machine has its data the approval can change, be taken back and end, and the machine is free after that.
func TestApprovalEndsBeforeTheMachineAsked(t *testing.T) {
	l := newK4allLab(t, nil)
	task := l.offered("one")

	a := l.approval("one")
	a.Spec.KernelArguments, a.Generation = []string{"ip=192.0.2.9::192.0.2.1:255.255.255.0::eno1:none"}, 2
	if err := l.client.Update(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if code, _ := l.call(protocol.PathInstallerData, l.me, protocol.InstallRequest{Task: task}, nil); code != http.StatusConflict {
		t.Errorf("the data of the older approval went out: %d", code)
	}
	l.reconcile("one")
	got := l.report(l.me, protocol.Report{})
	var plan protocol.Installer
	if code, body := l.call(protocol.PathInstaller, l.me, protocol.InstallRequest{Task: got.Task}, &plan); code != http.StatusOK || got.Task == task || plan.Arguments[len(plan.Arguments)-1] != a.Spec.KernelArguments[0] {
		t.Errorf("after the change: %d %s", code, body)
	}

	if err := l.client.Delete(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	l.reconcile("one")
	if h := l.lab.host(l.host); h.Status.K4all != nil || h.Status.Phase != v1alpha1.HostDiscovered || l.holds() {
		t.Errorf("taken back: %s, kickstart kept %v", h.Status.Phase, l.holds())
	}

	l.offered("two")
	l.clock = l.clock.Add(time.Hour)
	l.reconcile("two")
	if h, a := l.lab.host(l.host), l.approval("two"); h.Status.K4all != nil || l.holds() || a.Status.Phase != k4allv1.ApprovalFailed || !strings.Contains(a.Status.Message, "ended") {
		t.Errorf("ended: %s %q", a.Status.Phase, a.Status.Message)
	}
}

// Two approvals want the same machine at the same moment: one gets it, and a pool that comes with an older picture of
// the host gets nothing.
func TestTwoApprovalsAtOnce(t *testing.T) {
	for range 20 {
		l := newK4allLab(t, nil)
		older := l.lab.host(l.host)
		names := []string{"one", "two"}
		for _, n := range names {
			l.request(n, func(a *k4allv1.NodeApproval) { a.Spec.HostName = "nobody" })
			a := l.approval(n)
			a.Spec.HostName = l.host
			if err := l.client.Update(t.Context(), a); err != nil {
				t.Fatal(err)
			}
		}
		var both sync.WaitGroup
		for _, n := range names {
			both.Go(func() { l.reconcile(n) })
		}
		both.Wait()
		for _, n := range names { // whoever lost looks again
			l.reconcile(n)
		}
		accepted := map[k4allv1.NodeApprovalPhase]int{}
		for _, n := range names {
			accepted[l.approval(n).Status.Phase]++
		}
		if accepted[k4allv1.ApprovalAccepted] != 1 || accepted[k4allv1.ApprovalRefused] != 1 {
			t.Fatalf("%v", accepted)
		}
		hoststate.Claim(older, v1alpha1.HostClaim{Cluster: "demo", Pool: "metal", Namespace: "cloister-demo", Machine: "m1"})
		if err := l.client.Status().Update(t.Context(), older); err == nil {
			t.Fatal("a pool took a host that is kept for this cluster")
		}
	}
}

// Two requests for the kickstart at the same moment: one gets it.
func TestKickstartGoesOutOnce(t *testing.T) {
	l := newK4allLab(t, nil)
	task := l.offered("one")
	var all sync.WaitGroup
	var mu sync.Mutex
	got := 0
	for range 8 {
		all.Go(func() {
			if code, body := l.call(protocol.PathInstallerData, l.me, protocol.InstallRequest{Task: task}, nil); code == http.StatusOK || strings.Contains(body, "kickstart") {
				mu.Lock()
				got++
				mu.Unlock()
			}
		})
	}
	all.Wait()
	if got != 1 {
		t.Errorf("the kickstart went out %d times", got)
	}
}

// A machine that stops halfway is said to be stopped, its token ends, and it needs a new approval.
func TestInstallationStops(t *testing.T) {
	for name, c := range map[string]struct {
		stop func(l *k4allLab, token string)
		why  string
	}{
		"the installer says why": {func(l *k4allLab, token string) {
			if code := l.say(token, "failed", "no such image"); code != http.StatusOK {
				l.t.Errorf("failed: %d", code)
			}
		}, "no such image"},
		"silence": {func(l *k4allLab, _ string) {
			for _, after := range []time.Duration{hoststate.NextWordWithin, time.Second} {
				if l.lab.host(l.host).Status.Phase != v1alpha1.HostInstalling {
					l.t.Error("the installation ended too early")
				}
				l.clock = l.clock.Add(after)
				if err := l.s.stopSilent(l.t.Context(), time.Time{}); err != nil {
					l.t.Fatal(err)
				}
			}
		}, "stopped talking"},
		"its host is deleted": {func(l *k4allLab, _ string) {
			if err := l.client.Delete(l.t.Context(), l.lab.host(l.host)); err != nil {
				l.t.Fatal(err)
			}
		}, "its host was deleted"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newK4allLab(t, nil)
			task, token := l.fetched("one")
			if code, body := l.call(protocol.PathInstallerStart, l.me, protocol.InstallRequest{Task: task}, nil); code != http.StatusOK {
				t.Fatalf("start: %d %s", code, body)
			}
			if code := l.say(token, "started", ""); code != http.StatusOK {
				t.Fatalf("started: %d", code)
			}
			c.stop(l, token)
			l.reconcile("one")
			if a := l.approval("one"); a.Status.Phase != k4allv1.ApprovalFailed || !strings.Contains(a.Status.Message, c.why) {
				t.Errorf("%s %q", a.Status.Phase, a.Status.Message)
			}
			for _, event := range []string{"started", "progress?percent=50", "written", "failed"} {
				if code := l.say(token, event, ""); code != http.StatusConflict && code != http.StatusUnauthorized {
					t.Errorf("%s after the end: %d", event, code)
				}
			}
			l.clock = l.clock.Add(4 * time.Minute)
			_, me := l.enrol(l.token("rack"), k4allMachine())
			if got, h := l.report(me, protocol.Report{}), l.lab.host(l.host); got.Action != protocol.ActionWait || h.Status.Phase != v1alpha1.HostDiscovered {
				t.Errorf("after a new start: %s %s", got.Action, h.Status.Phase)
			}
			l.me = me
			if l.offered("again") == "" {
				t.Error("a new approval does not count")
			}
		})
	}
	t.Run("the live system goes on talking after the last question", func(t *testing.T) {
		l := newK4allLab(t, nil)
		l.fetched("one")
		l.report(l.me, protocol.Report{})
		if h := l.lab.host(l.host); h.Status.Phase != v1alpha1.HostFailed || !strings.Contains(h.Status.Message, "Nothing was erased") {
			t.Errorf("%s %q", h.Status.Phase, h.Status.Message)
		}
	})
}

// What an administrator of Cloister writes into a Host's status proves nothing.
func TestForgedHostStatusGivesNothing(t *testing.T) {
	l := newK4allLab(t, nil)
	other, them := l.enrol(l.token("rack"), machine(2))
	task := l.offered("one")
	h := l.lab.host(other)
	h.Status.K4all = l.lab.host(l.host).Status.K4all.DeepCopy()
	h.Status.Start = l.lab.host(l.host).Status.Start
	h.Status.Inventory = l.lab.host(l.host).Status.Inventory.DeepCopy()
	if err := l.client.Status().Update(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{protocol.PathInstaller, protocol.PathInstallerData, protocol.PathInstallerStart} {
		if code, body := l.call(path, them, protocol.InstallRequest{Task: task}, nil); code != http.StatusConflict || strings.Contains(body, joinData) {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
	// The same machine after another start, with the older start written back into its status.
	was := l.lab.host(l.host)
	l.clock = l.clock.Add(4 * time.Minute)
	_, me := l.enrol(l.token("rack"), k4allMachine())
	h = l.lab.host(l.host)
	h.Status.K4all, h.Status.Start = was.Status.K4all, was.Status.Start
	if err := l.client.Status().Update(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if code, body := l.call(protocol.PathInstallerData, me, protocol.InstallRequest{Task: task}, nil); code != http.StatusConflict || !strings.Contains(body, "started again") {
		t.Errorf("another start got: %d %s", code, body)
	}
}

// The boot server restarts while a machine is being installed: the installer still gets its files.
func TestInstallationOutlivesTheBootServer(t *testing.T) {
	l := newK4allLab(t, nil)
	task := l.offered("one")
	var plan protocol.Installer
	if code, body := l.call(protocol.PathInstaller, l.me, protocol.InstallRequest{Task: task}, &plan); code != http.StatusOK {
		t.Fatalf("plan: %d %s", code, body)
	}
	if code, body := l.call(protocol.PathInstallerData, l.me, protocol.InstallRequest{Task: task}, nil); code != http.StatusOK {
		t.Fatalf("data: %d %s", code, body)
	}
	l.reconcile("one")
	l.s.installers = &installerfiles.Store{Dir: l.s.DataDir, Client: http.DefaultClient}
	if err := l.s.syncInstallers(t.Context()); err != nil {
		t.Fatal(err)
	}
	if resp, _ := l.get(l.https, plan.Kernel.Path, nil); resp.StatusCode != http.StatusOK {
		t.Errorf("after a restart: %d", resp.StatusCode)
	}
}

func TestFilesOfTheInstallerNeedTheRightAddress(t *testing.T) {
	l := newK4allLab(t, nil)
	l.offered("one")
	for _, path := range []string{
		fmt.Sprintf("/installer/files/%s/x86_64/%s/images/install.img", strings.Repeat("0", 32), l.source.ListSHA256),
		"/installer/files//x86_64/" + l.source.ListSHA256 + "/images/install.img",
	} {
		if resp, body := l.get(l.https, path, nil); resp.StatusCode == http.StatusOK && strings.Contains(body, "content") {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
}
