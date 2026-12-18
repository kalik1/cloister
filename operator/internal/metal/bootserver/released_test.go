package bootserver

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/enrol"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

// installed brings a machine to a running node of the cluster demo and returns its host.
func (l *lab) installed(media string, n int) string {
	l.t.Helper()
	name, me := l.enrol(l.token(media), machine(n))
	l.approve(name, true)
	l.claim(name, "m1")
	if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, nil); code != http.StatusOK {
		l.t.Fatalf("install: %d %s", code, body)
	}
	l.report(me, protocol.Report{Event: protocol.EventWritten, Task: "task-m1"})
	return name
}

// takes tells whether a machine with this credential gets the bootstrap data of a claim.
func (l *lab) takes(bearer, machine string) bool {
	l.t.Helper()
	l.report(bearer, protocol.Report{})
	code, body := l.call(protocol.PathInstall, bearer, protocol.InstallRequest{Task: "task-" + machine}, nil)
	return code == http.StatusOK || strings.Contains(body, "join-")
}

// Root on a node of one cluster must not get the join data of another one. The node's pool gives the host back, the
// old system keeps running, reads the boot media that was left in the drive, and plays the erased machine.
func TestOldNodeGetsNoOtherClustersData(t *testing.T) {
	auto := func(m *v1alpha1.BootMedia) { m.Spec.AutoApprove = true }
	for name, c := range map[string]struct {
		media func(*v1alpha1.BootMedia)
		// early: the old node enrols while it still is a node, and tries to keep that credential over the release.
		early bool
		// eager: a person approves the host again before any machine came back.
		eager bool
	}{
		"enrols after the release":                           {},
		"enrolled before the release":                        {early: true},
		"with a media that approves":                         {media: auto},
		"enrolled before, with a media that approves":        {media: auto, early: true},
		"somebody approved the host before the machine came": {eager: true},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, bootMedia("rack", c.media))
			host := l.installed("rack", 1)
			var node string
			if c.early {
				_, node = l.enrol(l.token("rack"), machine(1))
			}
			l.release(host)
			if c.eager {
				l.approve(host, true)
			}
			if c.early {
				// What it got as a node was good for "start from your disk" only, and ended with the node.
				if code, _ := l.call(protocol.PathReport, node, protocol.Report{}, nil); code != http.StatusUnauthorized {
					t.Fatalf("the credential of the node still works after the release: %d", code)
				}
				if code, _ := l.call(protocol.PathReport, node, protocol.Report{Event: protocol.EventWiped, Task: "task-m1"}, nil); code != http.StatusUnauthorized {
					t.Fatalf("the node's credential reported a wipe: %d", code)
				}
			}
			l.clock = l.clock.Add(time.Hour)
			_, node = l.enrol(l.token("rack"), machine(1))
			if l.host(host).Spec.Approved {
				t.Fatal("the host is still approved: the machine vouched for itself")
			}

			// It says that it erased its disk, whatever it was told.
			got := l.report(node, protocol.Report{})
			if c.eager != (got.Action == protocol.ActionWait) {
				t.Errorf("told to %s", got.Action)
			}
			l.call(protocol.PathReport, node, protocol.Report{Event: protocol.EventWiped, Task: "task-m1"}, nil)
			h := l.host(host)
			if h.Spec.Approved || hoststate.MayServe(h, "cloister-other/other") {
				t.Fatalf("after its report the host serves another cluster: %+v %v", h.Spec, h.Annotations)
			}
			if c.eager && !hoststate.MustWipe(h) {
				t.Error("a wipe nobody may ask for counted")
			}

			// The metal driver would not give it to another cluster. The boot server must not rely on that.
			l.claimFor(host, "m2", "other")
			if l.takes(node, "m2") {
				t.Fatal("the old node got the join data of another cluster")
			}
			if h := l.host(host); hoststate.InstallReason(h) != hoststate.ReasonClaimed {
				t.Errorf("the claim moved on: %s", hoststate.InstallReason(h))
			}
		})
	}
}

// The cluster whose node the machine ran may have it back without anybody, a person opens it for the others.
func TestReleasedHostGoesBackToItsCluster(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	host := l.installed("rack", 1)
	l.release(host)
	l.clock = l.clock.Add(time.Hour)
	_, me := l.enrol(l.token("rack"), machine(1))
	got := l.report(me, protocol.Report{})
	if got.Action != protocol.ActionWipe {
		t.Fatalf("told to %s (%s)", got.Action, got.Message)
	}
	l.report(me, protocol.Report{Event: protocol.EventWiped, Task: got.Task})
	l.claim(host, "m3")
	if !l.takes(me, "m3") {
		t.Fatal("its own cluster did not get it back")
	}

	// The same again, and this time a person approves it: every cluster may have it.
	l.report(me, protocol.Report{Event: protocol.EventWritten, Task: "task-m3"})
	l.release(host)
	l.clock = l.clock.Add(time.Hour)
	_, me = l.enrol(l.token("rack"), machine(1))
	got = l.report(me, protocol.Report{})
	l.report(me, protocol.Report{Event: protocol.EventWiped, Task: got.Task})
	l.claimFor(host, "m4", "other")
	if l.takes(me, "m4") {
		t.Fatal("another cluster got it without a person")
	}
	l.approve(host, true)
	if !l.takes(me, "m4") {
		t.Error("an approved host must serve every cluster")
	}
}

// With a baseboard controller Cloister cuts the power and starts the machine from an ISO made for that one start.
// The machine that shows that ISO's token first is believed without a person.
func TestStartByCloisterNeedsNoPerson(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	host := l.installed("rack", 1)
	l.release(host)
	l.clock = l.clock.Add(time.Hour)
	token := l.start(host, "rack")
	_, me := l.enrol(token, machine(1))
	h := l.host(host)
	if !h.Spec.Approved || len(h.Annotations) != 0 {
		t.Fatalf("the approval did not come back: %+v %v", h.Spec, h.Annotations)
	}
	got := l.report(me, protocol.Report{})
	if got.Action != protocol.ActionWipe {
		t.Fatalf("told to %s", got.Action)
	}
	l.report(me, protocol.Report{Event: protocol.EventWiped, Task: got.Task})
	l.claimFor(host, "m2", "other")
	if !l.takes(me, "m2") {
		t.Error("a machine Cloister started and erased must serve every cluster")
	}
}

func TestAStartCountsOnce(t *testing.T) {
	for name, c := range map[string]struct {
		// token makes what the machine shows; the lab's helper noted a start for the host before.
		token func(l *lab, host, good string) string
		wait  time.Duration
		// machine that enrols; 1 is the host's own.
		machine int
		code    int
	}{
		"the start":                   {func(_ *lab, _, good string) string { return good }, 0, 1, http.StatusOK},
		"after the ISO's time":        {func(_ *lab, _, good string) string { return good }, 7 * time.Hour, 1, http.StatusForbidden},
		"an older start":              {func(l *lab, host, good string) string { l.start(host, "rack"); return good }, 0, 1, http.StatusForbidden},
		"shown by another machine":    {func(_ *lab, _, good string) string { return good }, 0, 2, http.StatusForbidden},
		"a start nobody noted":        {func(l *lab, host, _ string) string { return startTokenOf(l, host, "made-up") }, 0, 1, http.StatusForbidden},
		"a start for another machine": {func(l *lab, _, _ string) string { return startTokenOf(l, "host-zzz", "x") }, 0, 1, http.StatusForbidden},
		// The stick that was left in the drive still enrols the machine, but proves nothing about it.
		"the media's token": {func(l *lab, _, _ string) string { return l.token("rack") }, 0, 1, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, bootMedia("rack", nil))
			host := l.installed("rack", 1)
			l.release(host)
			l.clock = l.clock.Add(time.Hour)
			token := c.token(l, host, l.start(host, "rack"))
			l.clock = l.clock.Add(c.wait)
			code, _ := l.call(protocol.PathEnrol, "", protocol.EnrolRequest{Token: token, Inventory: machine(c.machine)}, nil)
			if code != c.code {
				t.Fatalf("enrol: %d, want %d", code, c.code)
			}
			if got, own := l.host(host).Spec.Approved, name == "the start"; got != own {
				t.Errorf("approved %v, want %v", got, own)
			}
		})
	}

	// Many requests with one start are one machine that asks again: one credential is left, and with its first
	// use the start is over, whoever reads the token later.
	l := newLab(t, bootMedia("rack", nil))
	host := l.installed("rack", 1)
	l.release(host)
	l.clock = l.clock.Add(time.Hour)
	token := l.start(host, "rack")
	var wg sync.WaitGroup
	var mu sync.Mutex
	var credentials []string
	for range 20 {
		wg.Go(func() {
			var me protocol.EnrolResponse
			if code, _ := l.call(protocol.PathEnrol, "", protocol.EnrolRequest{Token: token, Inventory: machine(1)}, &me); code == http.StatusOK {
				mu.Lock()
				credentials = append(credentials, enrol.Bearer(me.Host, me.Credential))
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	good := 0
	for _, c := range credentials {
		if code, _ := l.call(protocol.PathReport, c, protocol.Report{}, nil); code == http.StatusOK {
			good++
		}
	}
	if good != 1 {
		t.Errorf("%d credentials work after %d enrolments with one start", good, len(credentials))
	}
	if !l.host(host).Spec.Approved {
		t.Error("the machine that enrolled was not believed")
	}
	if code, _ := l.call(protocol.PathEnrol, "", protocol.EnrolRequest{Token: token, Inventory: machine(1)}, nil); code != http.StatusForbidden {
		t.Errorf("the start counted again after its credential was used: %d", code)
	}
	if r, err := hostrecord.Load(t.Context(), l.client, l.host(host)); err != nil || r.Start != nil {
		t.Errorf("the start is still in the record: %+v, %v", r.Start, err)
	}
}

// The answer to the enrolment of a start by Cloister can get lost. The token in the ISO is all the machine has, so
// it must be able to ask again at once, until it has a credential and uses it.
func TestStartAnswerLost(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	host := l.installed("rack", 1)
	l.release(host)
	l.clock = l.clock.Add(time.Hour)
	token := l.start(host, "rack")
	_, lost := l.enrol(token, machine(1))
	// 15 seconds later the agent tries again.
	l.clock = l.clock.Add(15 * time.Second)
	var me protocol.EnrolResponse
	if code, body := l.call(protocol.PathEnrol, "", protocol.EnrolRequest{Token: token, Inventory: machine(1)}, &me); code != http.StatusOK {
		t.Fatalf("the machine is locked out after one lost answer: %d %s", code, body)
	}
	if !l.host(host).Spec.Approved {
		t.Error("the approval did not come back")
	}
	if code, _ := l.call(protocol.PathReport, lost, protocol.Report{}, nil); code != http.StatusUnauthorized {
		t.Errorf("the credential that got lost still works: %d", code)
	}
	if got := l.report(enrol.Bearer(me.Host, me.Credential), protocol.Report{}); got.Action != protocol.ActionWipe {
		t.Errorf("told to %s", got.Action)
	}
	// From its first report on the machine has what it needs, and the token is worth nothing.
	l.clock = l.clock.Add(time.Hour)
	if code, _ := l.call(protocol.PathEnrol, "", protocol.EnrolRequest{Token: token, Inventory: machine(1)}, nil); code != http.StatusForbidden {
		t.Errorf("the start counted again: %d", code)
	}
}
