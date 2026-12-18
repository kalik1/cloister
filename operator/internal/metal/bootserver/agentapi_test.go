package bootserver

import (
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

func decode(t *testing.T, source string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(source, "data:;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The whole life of a machine: enrol, approve, install, join, release, wipe.
func TestLifeOfAHost(t *testing.T) {
	l := newLab(t, bootMedia("rack", func(m *v1alpha1.BootMedia) { m.Spec.HostLabels = map[string]string{"rack": "a"} }))
	name, me := l.enrol(l.token("rack"), machine(1))
	h := l.host(name)
	if h.Status.Phase != v1alpha1.HostDiscovered || h.Spec.Approved || h.Labels["rack"] != "a" || h.Status.Inventory.CPUs != 8 {
		t.Fatalf("after enrolment: %+v %+v", h.Spec, h.Status)
	}
	if got := l.report(me, protocol.Report{}); got.Action != protocol.ActionWait {
		t.Fatalf("a host nobody approved got %s", got.Action)
	}

	l.claim(name, "m1")
	if got := l.report(me, protocol.Report{}); got.Action != protocol.ActionWait {
		t.Fatalf("claimed but not approved: got %s", got.Action)
	}
	if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, nil); code != http.StatusConflict || strings.Contains(body, "join-") {
		t.Fatalf("bootstrap data without approval: %d %s", code, body)
	}

	l.approve(name, true)
	got := l.report(me, protocol.Report{})
	if got.Action != protocol.ActionInstall || got.Task != "task-m1" {
		t.Fatalf("got %+v", got)
	}
	var in protocol.Installation
	if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: got.Task}, &in); code != http.StatusOK {
		t.Fatalf("install: %d %s", code, body)
	}
	if in.Disk.Name != "sda" || in.Disk.ByID != "/dev/disk/by-id/ata-A" || !strings.Contains(string(in.Ignition), "join-m1") {
		t.Errorf("installation %+v", in.Disk)
	}
	l.report(me, protocol.Report{Event: protocol.EventProgress, Task: "task-m1", Progress: 40})
	if h := l.host(name); h.Status.Phase != v1alpha1.HostInstalling || h.Status.Progress != 40 {
		t.Errorf("%s %d%%", h.Status.Phase, h.Status.Progress)
	}
	if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: got.Task}, nil); code == http.StatusOK || strings.Contains(body, "join-") {
		t.Errorf("the bootstrap data went out again after the installation began: %d", code)
	}
	l.report(me, protocol.Report{Event: protocol.EventWritten, Task: "task-m1"})
	if h := l.host(name); h.Status.Phase != v1alpha1.HostRebooting {
		t.Errorf("%s", h.Status.Phase)
	}
	if code, _ := l.call(protocol.PathReport, me, protocol.Report{}, nil); code != http.StatusUnauthorized {
		t.Errorf("the credential must end with the live system: %d", code)
	}

	// It starts from the media again, by mistake, right away.
	_, me = l.enrol(l.token("rack"), machine(1))
	if got := l.report(me, protocol.Report{}); got.Action != protocol.ActionBootDisk || got.Disk.Name != "sda" {
		t.Errorf("an installed machine got %+v", got)
	}

	l.release(name)
	l.clock = l.clock.Add(time.Hour)
	_, me = l.enrol(l.token("rack"), machine(1))
	got = l.report(me, protocol.Report{})
	if got.Action != protocol.ActionWipe || got.Disk.ByID != "/dev/disk/by-id/ata-A" {
		t.Fatalf("a released host got %+v", got)
	}
	l.report(me, protocol.Report{Event: protocol.EventWiped, Task: got.Task})
	h = l.host(name)
	if h.Status.Phase != v1alpha1.HostAvailable || !strings.Contains(h.Status.Message, "cloister-demo/demo only") {
		t.Errorf("after the wipe: %s (%s)", h.Status.Phase, h.Status.Message)
	}
	if h.Spec.Approved {
		t.Error("the machine vouched for itself: its approval came back without a person")
	}
	if got := l.report(me, protocol.Report{}); got.Action != protocol.ActionWait {
		t.Errorf("a clean host got %s", got.Action)
	}
}

// Many requests at once start one installation: one disk, one task, and the data is gone from the cluster with the
// machine's first word about it.
func TestBootstrapDataIsForOneInstallation(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	name, me := l.enrol(l.token("rack"), machine(1))
	l.approve(name, true)
	l.claim(name, "m1")
	var wg sync.WaitGroup
	var mu sync.Mutex
	given := map[string]int{}
	for range 20 {
		wg.Go(func() {
			var in protocol.Installation
			if code, _ := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, &in); code == http.StatusOK {
				mu.Lock()
				given[in.Task+" "+in.Disk.ByID+" "+string(in.Ignition)]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(given) != 1 {
		t.Errorf("the requests got %d different installations: %v", len(given), given)
	}
	if h := l.host(name); hoststate.InstallReason(h) != hoststate.ReasonInstalling {
		t.Errorf("reason %s", hoststate.InstallReason(h))
	}
	l.report(me, protocol.Report{Event: protocol.EventProgress, Task: "task-m1", Progress: 1})
	if left, err := hostrecord.LoadInstall(t.Context(), l.client, l.host(name)); err != nil || left != nil {
		t.Errorf("the join data is still kept after the installation began: %v", err)
	}
	if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, nil); code == http.StatusOK || strings.Contains(body, "join-") {
		t.Errorf("given again after the installation began: %d", code)
	}
}

// The answer with the node's data can get lost: the host is Installing by then, and the machine has nothing. It asks
// again and gets the same installation, instead of waiting until its pool gives it up.
func TestInstallAnswerLost(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	name, me := l.enrol(l.token("rack"), machine(1))
	l.approve(name, true)
	l.claim(name, "m1")
	var first, second protocol.Installation
	if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, &first); code != http.StatusOK {
		t.Fatalf("install: %d %s", code, body)
	}
	// The machine never saw that answer. Its next report is a plain one.
	got := l.report(me, protocol.Report{})
	if got.Action != protocol.ActionInstall || got.Task != "task-m1" {
		t.Fatalf("a machine without its data was told to %s (%s)", got.Action, got.Message)
	}
	if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: got.Task}, &second); code != http.StatusOK {
		t.Fatalf("asking again: %d %s", code, body)
	}
	if second.Task != first.Task || second.Disk != first.Disk || string(second.Ignition) != string(first.Ignition) {
		t.Errorf("another installation the second time: %+v and %+v", first.Disk, second.Disk)
	}
	if h := l.host(name); h.Status.Phase != v1alpha1.HostInstalling {
		t.Errorf("%s: %s", h.Status.Phase, h.Status.Message)
	}

	// It stays one installation: nothing else is to be had this way.
	for name, c := range map[string]struct {
		task   string
		before func(l *lab, host, me string)
	}{
		"another task":           {"task-m2", func(*lab, string, string) {}},
		"the approval withdrawn": {"task-m1", func(l *lab, host, _ string) { l.approve(host, false) }},
		"the host given back":    {"task-m1", func(l *lab, host, _ string) { l.release(host) }},
		"the installation began": {"task-m1", func(l *lab, _, me string) {
			l.report(me, protocol.Report{Event: protocol.EventProgress, Task: "task-m1", Progress: 3})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, bootMedia("rack", nil))
			host, me := l.enrol(l.token("rack"), machine(1))
			l.approve(host, true)
			l.claim(host, "m1")
			if code, _ := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, nil); code != http.StatusOK {
				t.Fatal(code)
			}
			c.before(l, host, me)
			if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: c.task}, nil); code == http.StatusOK || strings.Contains(body, "join-") {
				t.Errorf("the data went out again: %d", code)
			}
		})
	}
}

// A machine that had its node's data and reports as if nothing happened lost it, with a disk half written.
func TestIdleInTheMiddleOfAnInstallation(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	name, me := l.enrol(l.token("rack"), machine(1))
	l.approve(name, true)
	l.claim(name, "m1")
	if code, _ := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, nil); code != http.StatusOK {
		t.Fatal(code)
	}
	l.report(me, protocol.Report{Event: protocol.EventProgress, Task: "task-m1", Progress: 30})
	if got := l.report(me, protocol.Report{}); got.Action != protocol.ActionWait {
		t.Errorf("told to %s", got.Action)
	}
	if h := l.host(name); h.Status.Phase != v1alpha1.HostFailed || !strings.Contains(h.Status.Message, "stopped in the middle") {
		t.Errorf("%s: %s", h.Status.Phase, h.Status.Message)
	}
}

func TestAHostOnlySeesItself(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	one, _ := l.enrol(l.token("rack"), machine(1))
	two, second := l.enrol(l.token("rack"), machine(2))
	l.approve(one, true)
	l.approve(two, true)
	l.claim(one, "m1")

	if got := l.report(second, protocol.Report{}); got.Action != protocol.ActionWait {
		t.Errorf("the other host got %+v", got)
	}
	if code, body := l.call(protocol.PathInstall, second, protocol.InstallRequest{Task: "task-m1"}, nil); code == http.StatusOK || strings.Contains(body, "join-") {
		t.Errorf("another host took the bootstrap data: %d", code)
	}
	for name, bearer := range map[string]string{
		"its credential with another name": strings.Replace(second, two, one, 1),
		"none":                             "",
		"a made-up host":                   "Bearer ../x:y",
		"a guess":                          "Bearer " + one + ":guess",
	} {
		if code, _ := l.call(protocol.PathInstall, bearer, protocol.InstallRequest{Task: "task-m1"}, nil); code != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, code)
		}
	}
}

func TestEnrolmentNeedsAGoodToken(t *testing.T) {
	past := &metav1.Time{Time: time.Now().Add(-time.Hour)}
	l := newLab(t, bootMedia("rack", nil),
		bootMedia("old", func(m *v1alpha1.BootMedia) { m.Spec.ExpiresAt = past }),
		bootMedia("gone", func(m *v1alpha1.BootMedia) { m.Spec.Revoked = true }))
	used := l.ticket("rack")
	l.enrol(used, machine(9))
	for name, token := range map[string]string{
		"nothing":        "",
		"expired":        l.token("old"),
		"revoked":        l.token("gone"),
		"unknown media":  l.token("nobody"),
		"a used ticket":  used,
		"changed ticket": l.ticket("rack") + "x",
	} {
		if code, _ := l.call(protocol.PathEnrol, "", protocol.EnrolRequest{Token: token, Inventory: machine(1)}, nil); code != http.StatusForbidden {
			t.Errorf("%s: %d", name, code)
		}
	}
}

// A machine that says it is a known one gets what the proof it brings is worth.
func TestComingBack(t *testing.T) {
	auto := func(m *v1alpha1.BootMedia) { m.Spec.AutoApprove = true }
	for name, c := range map[string]struct {
		media    func(*v1alpha1.BootMedia)
		ticket   bool
		claimed  bool
		after    time.Duration
		code     int
		approved bool
	}{
		"while it still answers":                         {nil, false, false, time.Minute, http.StatusConflict, true},
		"with its media":                                 {nil, false, false, time.Hour, http.StatusOK, true},
		"over the network":                               {nil, true, false, time.Hour, http.StatusOK, false},
		"over the network, media that approves":          {auto, true, false, time.Hour, http.StatusOK, false},
		"with an expired media":                          {nil, false, false, 200 * time.Hour, http.StatusOK, false},
		"while bootstrap data waits for it":              {nil, false, true, time.Hour, http.StatusOK, false},
		"while data waits, with a media that approves":   {auto, false, true, time.Hour, http.StatusOK, true},
		"while data waits, approving media that expired": {auto, false, true, 200 * time.Hour, http.StatusOK, false},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, bootMedia("rack", c.media))
			host, old := l.enrol(l.token("rack"), machine(1))
			l.approve(host, true)
			if c.claimed {
				l.claim(host, "m1")
			}
			l.clock = l.clock.Add(c.after)
			token := l.token("rack")
			if c.ticket {
				token = l.ticket("rack")
			}
			code, _ := l.call(protocol.PathEnrol, "", protocol.EnrolRequest{Token: token, Inventory: machine(1)}, nil)
			if code != c.code || l.host(host).Spec.Approved != c.approved {
				t.Errorf("got %d, approved %v", code, l.host(host).Spec.Approved)
			}
			if c.code == http.StatusOK {
				if code, _ := l.call(protocol.PathReport, old, protocol.Report{}, nil); code != http.StatusUnauthorized {
					t.Errorf("the credential of the earlier start still works: %d", code)
				}
			}
		})
	}
}

func TestAutoApproveIsForMediaOnly(t *testing.T) {
	l := newLab(t, bootMedia("rack", func(m *v1alpha1.BootMedia) { m.Spec.AutoApprove = true; m.Spec.ReservedFor = "demo" }))
	a, _ := l.enrol(l.token("rack"), machine(1))
	b, _ := l.enrol(l.ticket("rack"), machine(2))
	if h := l.host(a); !h.Spec.Approved || h.Spec.ReservedFor != "demo" {
		t.Errorf("with the ISO: %+v", h.Spec)
	}
	if l.host(b).Spec.Approved {
		t.Error("a start over plain HTTP was approved without a person")
	}
}

func TestReleasedHostIsNotWipedWithoutApproval(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	name, me := l.enrol(l.token("rack"), machine(1))
	l.approve(name, true)
	l.claim(name, "m1")
	if code, _ := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, nil); code != http.StatusOK {
		t.Fatal(code)
	}
	l.approve(name, false)
	l.release(name)
	if got := l.report(me, protocol.Report{}); got.Action != protocol.ActionWait {
		t.Errorf("got %s", got.Action)
	}
	if code, _ := l.call(protocol.PathReport, me, protocol.Report{Event: protocol.EventWiped, Task: "task-m1"}, nil); code != http.StatusOK {
		t.Errorf("a report about the right task: %d", code)
	}
	if h := l.host(name); !hoststate.MustWipe(h) {
		t.Error("a wipe nobody approved counted")
	}
	// A report about a wipe nobody asked for must not free the host.
	if code, _ := l.call(protocol.PathReport, me, protocol.Report{Event: protocol.EventWiped, Task: "made-up"}, nil); code != http.StatusConflict {
		t.Errorf("a made-up wipe: %d", code)
	}
	if h := l.host(name); h.Status.Phase != v1alpha1.HostReleasing {
		t.Errorf("phase %s", h.Status.Phase)
	}
}

func TestReleasedWhileInstalling(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	name, me := l.enrol(l.token("rack"), machine(1))
	l.approve(name, true)
	l.claim(name, "m1")
	if code, _ := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, nil); code != http.StatusOK {
		t.Fatal(code)
	}
	l.release(name)
	if code, _ := l.call(protocol.PathReport, me, protocol.Report{Event: protocol.EventWritten, Task: "task-m1"}, nil); code != http.StatusConflict {
		t.Errorf("a node nobody wants may start: %d", code)
	}
	if got := l.report(me, protocol.Report{}); got.Action != protocol.ActionWipe || got.Disk.Name != "sda" {
		t.Errorf("then it must be erased, got %+v", got)
	}
}

// The rule that chooses a disk is for installations. A wipe goes to the disk that was written, also when the rule
// would choose another one by now.
func TestWipeGoesToTheInstalledDisk(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	name, me := l.enrol(l.token("rack"), machine(1))
	l.approve(name, true)
	l.claim(name, "m1")
	var in protocol.Installation
	if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, &in); code != http.StatusOK || in.Disk.Name != "sda" {
		t.Fatalf("install: %d %s", code, body)
	}
	l.report(me, protocol.Report{Event: protocol.EventWritten, Task: "task-m1"})
	l.release(name)
	l.clock = l.clock.Add(time.Hour)

	later := machine(1)
	later.Disks[0].HasData, later.Disks[1].HasData = true, false
	if d, err := hoststate.ChooseDisk(&later); err != nil || d.Name != "sdb" {
		t.Fatalf("the test needs the rule to choose the other disk: %s, %v", d.Name, err)
	}
	_, me = l.enrol(l.token("rack"), later)
	if got := l.report(me, protocol.Report{Inventory: &later}); got.Action != protocol.ActionWipe || got.Disk.ByID != in.Disk.ByID {
		t.Errorf("the wipe goes to another disk: %+v", got.Disk)
	}
}

func TestDiskChosenAfterTheClaim(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	name, me := l.enrol(l.token("rack"), machine(1))
	h := l.host(name)
	h.Spec.Approved, h.Spec.InstallDisk = true, "/dev/disk/by-id/ata-GONE"
	if err := l.client.Update(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	l.claim(name, "m1")
	if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, nil); code != http.StatusConflict || strings.Contains(body, "join-") {
		t.Errorf("%d %s", code, body)
	}
	l.release(name)
	if h := l.host(name); h.Status.Phase == v1alpha1.HostReleasing {
		t.Error("nothing was written, so there is nothing to wipe")
	}
}

func TestClean(t *testing.T) {
	in := machine(1)
	in.Product = "Server\x1b[31m\u0000" + strings.Repeat("x", 500)
	in.Firmware = "<script>"
	in.Disks = append(in.Disks, v1alpha1.HostDisk{Name: "../../etc/passwd", Size: resource.MustParse("1T")},
		v1alpha1.HostDisk{Name: "sdc", ByID: "/dev/disk/by-id/../../sda", Size: resource.MustParse("1T")})
	in.NICs = append(in.NICs, v1alpha1.HostNIC{Name: "eno2", MAC: "nonsense"})
	in.Disks[0].Aliases = append([]string{"/dev/disk/by-id/wwn-0x5000", "/dev/disk/by-id/../../etc", "/dev/disk/by-path/pci-0000:00:1f.2-ata-1"},
		slices.Repeat([]string{"/dev/disk/by-id/more"}, 40)...)
	out := clean(in)
	if a := out.Disks[0].Aliases; len(a) != maxAliases-1 || a[0] != "/dev/disk/by-id/wwn-0x5000" || a[1] != "/dev/disk/by-path/pci-0000:00:1f.2-ata-1" {
		t.Errorf("other names of a disk: %d, %v", len(a), a)
	}
	two := machine(1)
	two.NICs = append(two.NICs, two.NICs[0], two.NICs[0])
	two.NICs[1].Name, two.NICs[1].Uplink, two.NICs[2].Name, two.NICs[2].Uplink = "eno2", true, "eno3", true
	if n := clean(two).NICs; len(n) != 3 || n[0].Uplink || !n[1].Uplink || n[2].Uplink {
		t.Errorf("a machine reaches Cloister through one card: %+v", n)
	}
	if strings.ContainsAny(out.Product, "\x1b\x00") || len(out.Product) > maxText || out.Firmware != "" {
		t.Errorf("text %q, firmware %q", out.Product, out.Firmware)
	}
	if len(out.Disks) != 3 || out.Disks[2].ByID != "" || len(out.NICs) != 1 {
		t.Errorf("disks %+v, NICs %+v", out.Disks, out.NICs)
	}
}

func TestHostName(t *testing.T) {
	a, b := machine(1), machine(1)
	b.NICs[0].MAC = "52:54:00:ff:ff:ff" // the same board and the same useless serial numbers
	one, _ := hostName(&a)
	again, _ := hostName(&a)
	two, _ := hostName(&b)
	if one != again || one == two || !strings.HasPrefix(one, "host-") {
		t.Errorf("%s %s %s", one, again, two)
	}
	if _, err := hostName(&v1alpha1.HostInventory{}); err == nil {
		t.Error("a machine without a network card has no name")
	}
}
