package bootserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

func (l *k4allLab) wants(name string, phase k4allv1.NodeApprovalPhase, why string) {
	l.t.Helper()
	if a := l.approval(name); a.Status.Phase != phase || !strings.Contains(a.Status.Message, why) {
		l.t.Errorf("%s: %s %q, want %s with %q", name, a.Status.Phase, a.Status.Message, phase, why)
	}
}

// installing brings the machine to the point where its disk is being written, and returns the installer's token.
func (l *k4allLab) installing(name string) string {
	l.t.Helper()
	task, token := l.fetched(name)
	if code, body := l.call(protocol.PathInstallerStart, l.me, protocol.InstallRequest{Task: task}, nil); code != http.StatusOK {
		l.t.Fatalf("start: %d %s", code, body)
	}
	if code := l.say(token, "started", ""); code != http.StatusOK {
		l.t.Fatalf("started: %d", code)
	}
	return token
}

// nodeIsReady does what k4all's operator does when the machine's node is Ready.
func (l *k4allLab) nodeIsReady(name, node string) {
	l.t.Helper()
	a := l.approval(name)
	meta.SetStatusCondition(&a.Status.Conditions, metav1.Condition{Type: k4allv1.ConditionNodeReady, Status: metav1.ConditionTrue, Reason: "NodeReady", Message: node})
	if err := l.client.Status().Update(l.t.Context(), a); err != nil {
		l.t.Fatal(err)
	}
}

// An address with a shell's signs in it never gets into a script or a kernel's command line: the server goes on with the
// address it had.
func TestAddressWithSignsOfAShell(t *testing.T) {
	l := newK4allLab(t, nil)
	change := func(change func(*v1alpha1.CloisterConfig)) error {
		c := &v1alpha1.CloisterConfig{}
		if err := l.client.Get(t.Context(), client.ObjectKey{Name: v1alpha1.ConfigName}, c); err != nil {
			t.Fatal(err)
		}
		change(c)
		if err := l.client.Update(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		return l.s.refresh(t.Context())
	}
	for _, bad := range []func(*v1alpha1.CloisterConfig){
		func(c *v1alpha1.CloisterConfig) { c.Spec.Metal.ExternalURL = "https://192.0.2.1$(id):30443" },
		func(c *v1alpha1.CloisterConfig) { c.Spec.Metal.ExternalURL, c.Spec.NodeAddress = "", "192.0.2.1`id`" },
	} {
		if err := change(bad); err == nil {
			t.Error("the address was taken")
		}
	}
	if have := l.s.live.Load().urls; have.HTTPS != "https://192.0.2.1:30443" || have.HTTP != "http://192.0.2.1:30080" {
		t.Errorf("the server is at %+v now", have)
	}
	if err := change(func(c *v1alpha1.CloisterConfig) { c.Spec.Metal.ExternalURL = "https://boot.example:8443" }); err != nil {
		t.Errorf("a normal name: %v", err)
	}
}

// What a boot media gave to the machine counts, not what the media says by now.
func TestMediaThatIsNotTheOneOfTheStart(t *testing.T) {
	withKey := func(m *v1alpha1.BootMedia) { m.Spec.SSHAuthorizedKeys = []string{"ssh-ed25519 AAAA ada"} }
	for name, c := range map[string]struct {
		media func(*v1alpha1.BootMedia)
		after func(l *k4allLab)
		why   string
	}{
		"its key was taken out": {withKey, func(l *k4allLab) {
			l.changeMedia(func(m *v1alpha1.BootMedia) { m.Spec.SSHAuthorizedKeys = nil })
		}, "changed since it was made"},
		"another one has its name": {withKey, func(l *k4allLab) {
			m := bootMedia("rack", nil)
			if err := l.client.Delete(l.t.Context(), m); err != nil {
				l.t.Fatal(err)
			}
			m = bootMedia("rack", nil)
			m.UID = "another"
			if err := l.client.Create(l.t.Context(), m); err != nil {
				l.t.Fatal(err)
			}
		}, "another one has its name"},
		"a login by a kernel argument": {func(m *v1alpha1.BootMedia) {
			m.Spec.KernelArguments = []string{"console=ttyS0", "systemd.debug_shell=ttyS0"}
		}, nil, "console= only"},
		"another config by a kernel argument": {func(m *v1alpha1.BootMedia) {
			m.Spec.KernelArguments = []string{"ignition.config.url=http://192.0.2.66/x"}
		}, nil, "console= only"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newK4allLab(t, c.media)
			if c.after != nil {
				l.request("before", nil)
				l.wants("before", k4allv1.ApprovalRefused, "")
				c.after(l)
			}
			l.request("one", nil)
			l.wants("one", k4allv1.ApprovalRefused, c.why)
			if l.lab.host(l.host).Status.K4all != nil || l.holds() {
				t.Error("the machine is kept, or a kickstart waits")
			}
		})
	}
	t.Run("a serial console is fine", func(t *testing.T) {
		l := newK4allLab(t, func(m *v1alpha1.BootMedia) {
			m.Spec.KernelArguments = []string{"console=tty0", "console=ttyS0,115200n8"}
		})
		l.offered("one")
	})
	t.Run("changed after the approval", func(t *testing.T) {
		l := newK4allLab(t, nil)
		task := l.offered("one")
		l.changeMedia(func(m *v1alpha1.BootMedia) { m.Spec.Description = "rack 7" })
		if code, body := l.call(protocol.PathInstallerData, l.me, protocol.InstallRequest{Task: task}, nil); code != http.StatusConflict || !strings.Contains(body, "changed since") {
			t.Errorf("got %d %s", code, body)
		}
	})
}

// How the machine started is on the host, and a start that somebody on the way could change needs a word in the approval.
func TestStartOverTheNetwork(t *testing.T) {
	for name, c := range map[string]struct {
		token func(l *k4allLab) string
		from  v1alpha1.HostStartedFrom
		why   string
	}{
		"network":   {func(l *k4allLab) string { return l.fromTheNetwork("rack") }, v1alpha1.StartedFromNetwork, "started over the network"},
		"baseboard": {func(l *k4allLab) string { return l.start(l.host, "rack") }, v1alpha1.StartedFromBaseboard, "baseboard controller"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newK4allLab(t, nil)
			if h := l.lab.host(l.host); h.Status.StartedFrom != v1alpha1.StartedFromMedia {
				t.Errorf("from an ISO: %q", h.Status.StartedFrom)
			}
			l.clock = l.clock.Add(4 * time.Minute)
			_, l.me = l.enrol(c.token(l), k4allMachine())
			if h := l.lab.host(l.host); h.Status.StartedFrom != c.from {
				t.Errorf("the host says %q", h.Status.StartedFrom)
			}
			l.request("one", nil)
			l.wants("one", k4allv1.ApprovalRefused, c.why)
			// What the host says is no proof: Cloister's administrators can write it.
			h := l.lab.host(l.host)
			h.Status.StartedFrom = v1alpha1.StartedFromMedia
			if err := l.client.Status().Update(t.Context(), h); err != nil {
				t.Fatal(err)
			}
			l.reconcile("one")
			l.wants("one", k4allv1.ApprovalRefused, c.why)

			l.request("two", func(a *k4allv1.NodeApproval) { a.Spec.AllowNetworkStart = true })
			l.wants("two", k4allv1.ApprovalAccepted, "")
		})
	}
}

// The installer's report "written" got lost, and the node is Ready all the same.
func TestReadyNodeIsNeverAFreeMachine(t *testing.T) {
	for _, silent := range []bool{false, true} {
		for _, controllerIsAway := range []bool{false, true} {
			l := newK4allLab(t, nil)
			l.installing("one")
			if silent {
				l.clock = l.clock.Add(hoststate.NextWordWithin + time.Second)
				if err := l.s.stopSilent(t.Context(), time.Time{}); err != nil {
					t.Fatal(err)
				}
				l.reconcile("one")
				l.wants("one", k4allv1.ApprovalFailed, "stopped talking")
			}
			l.nodeIsReady("one", "worker-7")
			if !controllerIsAway {
				l.reconcile("one")
				l.wants("one", k4allv1.ApprovalInstalled, "worker-7")
			}
			l.clock = l.clock.Add(4 * time.Minute)
			_, me := l.enrol(l.ticket("rack"), k4allMachine())
			got, h := l.report(me, protocol.Report{}), l.lab.host(l.host)
			if got.Action != protocol.ActionBootDisk || h.Status.Phase != v1alpha1.HostJoined || h.Status.K4all.NodeName != "worker-7" {
				t.Errorf("silent %v, controller away %v: told to %s; the host is %s: %s", silent, controllerIsAway, got.Action, h.Status.Phase, h.Status.Message)
			}
		}
	}
	// Without the word of k4all's operator the installation has failed, and the machine is free after a new start.
	l := newK4allLab(t, nil)
	token := l.installing("one")
	l.say(token, "failed", "no such image")
	l.clock = l.clock.Add(4 * time.Minute)
	l.enrol(l.token("rack"), k4allMachine())
	if h := l.lab.host(l.host); h.Status.Phase != v1alpha1.HostDiscovered {
		t.Errorf("after a failure: %s", h.Status.Phase)
	}
}

// The machine hangs up in the middle of the hand-over, or the boot server stops: the approval does not hang for ever.
func TestHandOverThatIsInterrupted(t *testing.T) {
	t.Run("the machine hangs up", func(t *testing.T) {
		l := newK4allLab(t, nil)
		task := l.offered("one")
		ctx, hangUp := context.WithCancel(t.Context())
		inner := l.s.Client
		l.s.Client = interceptor.NewClient(inner.(client.WithWatch), interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, o client.Object, opts ...client.SubResourceUpdateOption) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				err := c.SubResource(sub).Update(ctx, o, opts...)
				if a, ok := o.(*k4allv1.NodeApproval); ok && a.Status.FetchedAt != nil {
					hangUp()
				}
				return err
			},
			Update: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return c.Update(ctx, o, opts...)
			},
		})
		req := httptest.NewRequest(http.MethodPost, protocol.PathInstallerData, nil)
		req.Header.Set("Authorization", l.me)
		h, record, err := l.s.authenticate(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = l.s.installerData(ctx, h, record, protocol.InstallRequest{Task: task})
		l.s.Client = inner
		if step := hoststate.K4allStep(l.lab.host(l.host)); step != v1alpha1.K4allFetched || l.holds() {
			t.Errorf("the hand-over stopped half way: the host is %s, a kickstart waits: %v", step, l.holds())
		}
	})
	t.Run("the boot server stops", func(t *testing.T) {
		l := newK4allLab(t, nil)
		task := l.offered("one")
		inner, stopped := l.s.Client, false
		gone := errors.New("the process is gone")
		l.s.Client = interceptor.NewClient(inner.(client.WithWatch), interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, o client.Object, opts ...client.SubResourceUpdateOption) error {
				if stopped {
					return gone
				}
				_, stopped = o.(*k4allv1.NodeApproval)
				return c.SubResource(sub).Update(ctx, o, opts...)
			},
			Update: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
				if stopped {
					return gone
				}
				return c.Update(ctx, o, opts...)
			},
		})
		if code, _ := l.call(protocol.PathInstallerData, l.me, protocol.InstallRequest{Task: task}, nil); code == http.StatusOK {
			t.Fatal("the machine got its data")
		}
		l.s.Client = inner
		l.reconcile("one")
		if step := hoststate.K4allStep(l.lab.host(l.host)); step != v1alpha1.K4allAccepted {
			t.Fatalf("the test needs a hand-over that stopped half way, and the host is %s", step)
		}
		l.clock = l.clock.Add(hoststate.FirstWordWithin + time.Second)
		l.report(l.me, protocol.Report{})
		l.reconcile("one")
		l.wants("one", k4allv1.ApprovalFailed, "Nothing was erased")
		if h := l.lab.host(l.host); h.Status.Phase != v1alpha1.HostFailed || l.holds() {
			t.Errorf("the host is %s, a kickstart waits: %v", h.Status.Phase, l.holds())
		}
	})
}

// A silence that nobody listened to does not count.
func TestBootServerWasAway(t *testing.T) {
	l := newK4allLab(t, nil)
	token := l.installing("one")
	l.clock = l.clock.Add(3 * time.Hour)
	back := l.clock
	for _, after := range []time.Duration{0, hoststate.NextWordWithin} {
		l.clock = back.Add(after)
		if err := l.s.stopSilent(t.Context(), back); err != nil {
			t.Fatal(err)
		}
		if h := l.lab.host(l.host); h.Status.Phase != v1alpha1.HostInstalling {
			t.Fatalf("%s after the server was back: %s %q", after, h.Status.Phase, h.Status.Message)
		}
	}
	if code := l.say(token, "progress?percent=60", "The system is written."); code != http.StatusOK {
		t.Errorf("the installer's next word: %d", code)
	}
	l.clock = l.clock.Add(hoststate.NextWordWithin + time.Second)
	if err := l.s.stopSilent(t.Context(), back); err != nil {
		t.Fatal(err)
	}
	if h := l.lab.host(l.host); h.Status.Phase != v1alpha1.HostFailed || !strings.Contains(h.Status.Message, "20 minutes") {
		t.Errorf("%s %q", h.Status.Phase, h.Status.Message)
	}
}

// While the installer starts nobody talks for the machine. Somebody who knows its serial numbers does not get its place.
func TestNobodyTakesThePlaceOfAnInstallation(t *testing.T) {
	l := newK4allLab(t, nil)
	task, token := l.fetched("one")
	if code, body := l.call(protocol.PathInstallerStart, l.me, protocol.InstallRequest{Task: task}, nil); code != http.StatusOK {
		t.Fatalf("start: %d %s", code, body)
	}
	try := func(at string) {
		t.Helper()
		l.clock = l.clock.Add(hoststate.OfflineAfter + time.Second)
		for _, other := range []string{l.ticket("rack"), l.token("rack")} {
			code, body := l.call(protocol.PathEnrol, "", protocol.EnrolRequest{Token: other, Inventory: k4allMachine()}, nil)
			if code != http.StatusConflict || !strings.Contains(body, "is being installed") {
				t.Errorf("%s: %d %s", at, code, body)
			}
		}
	}
	try("before the first word")
	if code := l.say(token, "started", ""); code != http.StatusOK {
		t.Fatalf("the installation was ended: %d", code)
	}
	try("while the disk is written")
	if code := l.say(token, "written", ""); code != http.StatusOK {
		t.Errorf("written: %d", code)
	}
}
