package bootserver

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

// A node that runs does not report, so the boot server cannot tell it from a machine that is off. Whoever has a
// token and knows the node's serial numbers can enrol in its place. They must get nothing a node's start from the
// media by mistake does not need, and must not change the host: its addresses go to the node's Machine.
func TestNobodyTakesThePlaceOfANode(t *testing.T) {
	for name, c := range map[string]struct {
		token  func(*lab) string
		joined bool
	}{
		"with the media, node restarting":     {func(l *lab) string { return l.token("rack") }, false},
		"with the media, node joined":         {func(l *lab) string { return l.token("rack") }, true},
		"over the network, node joined":       {func(l *lab) string { return l.ticket("rack") }, true},
		"with a media that approves, joined":  {func(l *lab) string { return l.token("auto") }, true},
		"started by Cloister through the BMC": {nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, bootMedia("rack", nil), bootMedia("auto", func(m *v1alpha1.BootMedia) { m.Spec.AutoApprove = true }))
			host := l.installed("rack", 1)
			if c.joined {
				h := l.host(host)
				hoststate.Joined(h, "rack-1")
				if err := l.client.Status().Update(t.Context(), h); err != nil {
					t.Fatal(err)
				}
			}
			before := l.host(host)
			l.clock = l.clock.Add(time.Hour)

			// The same machine as far as anybody can tell, with addresses of the stranger's choice.
			stranger := machine(1)
			stranger.NICs[0].Addresses = []string{"203.0.113.66"}
			stranger.CPUs = 999
			token := ""
			if c.token != nil {
				token = c.token(l)
			} else {
				token = l.start(host, "rack")
			}
			_, me := l.enrol(token, stranger)
			got := l.report(me, protocol.Report{Inventory: &stranger})
			if got.Action != protocol.ActionBootDisk || got.Disk == nil || got.Disk.Name != "sda" {
				t.Errorf("a node that started from the media must be sent on to its disk, got %+v", got)
			}
			for _, r := range []protocol.Report{
				{Event: protocol.EventFailed, Task: "task-m1", Message: "made up"},
				{Event: protocol.EventWiped, Task: "task-m1"},
				{Event: protocol.EventProgress, Task: "task-m1", Progress: 1},
			} {
				l.call(protocol.PathReport, me, r, nil)
			}
			if code, body := l.call(protocol.PathInstall, me, protocol.InstallRequest{Task: "task-m1"}, nil); code == http.StatusOK || strings.Contains(body, "join-") {
				t.Errorf("install: %d", code)
			}
			after := l.host(host)
			if !equality.Semantic.DeepEqual(before.Status, after.Status) || !equality.Semantic.DeepEqual(before.Spec, after.Spec) {
				t.Errorf("the host of a node changed:\nbefore %+v\nafter  %+v", before.Status, after.Status)
			}

			// The node's own start from the media is not kept waiting by the stranger's.
			_, own := l.enrol(l.token("rack"), machine(1))
			if got := l.report(own, protocol.Report{}); got.Action != protocol.ActionBootDisk {
				t.Errorf("the node itself got %s", got.Action)
			}
			if code, _ := l.call(protocol.PathReport, me, protocol.Report{}, nil); code != http.StatusUnauthorized {
				t.Errorf("the stranger's credential outlived the next start: %d", code)
			}
		})
	}
}

// A machine that enrols for good gets a credential that counts again.
func TestDiskOnlyEndsWithTheNextEnrolment(t *testing.T) {
	l := newLab(t, bootMedia("rack", nil))
	host := l.installed("rack", 1)
	l.enrol(l.token("rack"), machine(1))
	if r, err := hostrecord.Load(t.Context(), l.client, l.host(host)); err != nil || !r.DiskOnly {
		t.Fatalf("record %+v, %v", r, err)
	}
	l.release(host)
	l.clock = l.clock.Add(time.Hour)
	_, me := l.enrol(l.token("rack"), machine(1))
	if r, err := hostrecord.Load(t.Context(), l.client, l.host(host)); err != nil || r.DiskOnly {
		t.Fatalf("record %+v, %v", r, err)
	}
	if got := l.report(me, protocol.Report{}); got.Action != protocol.ActionWipe {
		t.Errorf("told to %s", got.Action)
	}
}
