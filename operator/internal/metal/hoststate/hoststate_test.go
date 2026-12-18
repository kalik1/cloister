package hoststate

import (
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

var (
	now   = time.Unix(1_800_000_000, 0)
	claim = v1alpha1.HostClaim{Cluster: "demo", Pool: "metal", Namespace: "cloister-demo", Machine: "metal-1"}
)

func host(seen time.Duration, approved bool) *v1alpha1.Host {
	t := metav1.NewTime(now.Add(-seen))
	return &v1alpha1.Host{Spec: v1alpha1.HostSpec{Approved: approved}, Status: v1alpha1.HostStatus{LastSeen: &t}}
}

func TestPhase(t *testing.T) {
	no := false
	for name, c := range map[string]struct {
		host *v1alpha1.Host
		do   func(*v1alpha1.Host)
		want v1alpha1.HostPhase
	}{
		"new":            {host(0, false), nil, v1alpha1.HostDiscovered},
		"approved":       {host(0, true), nil, v1alpha1.HostAvailable},
		"silent":         {host(time.Hour, true), nil, v1alpha1.HostOffline},
		"never seen":     {&v1alpha1.Host{}, nil, v1alpha1.HostOffline},
		"in maintenance": {host(0, true), func(h *v1alpha1.Host) { h.Spec.Maintenance = true }, v1alpha1.HostMaintenance},
		"claimed":        {host(0, true), func(h *v1alpha1.Host) { Claim(h, claim) }, v1alpha1.HostClaimed},
		"installing": {host(0, true), func(h *v1alpha1.Host) {
			Claim(h, claim)
			Installing(h, "sda")
		}, v1alpha1.HostInstalling},
		"stopped while installing": {host(time.Hour, true), func(h *v1alpha1.Host) {
			Claim(h, claim)
			Installing(h, "sda")
		}, v1alpha1.HostOffline},
		"restarting is silent and fine": {host(time.Hour, true), func(h *v1alpha1.Host) {
			Claim(h, claim)
			Installing(h, "sda")
			Written(h)
		}, v1alpha1.HostRebooting},
		"joined": {host(time.Hour, true), func(h *v1alpha1.Host) {
			Claim(h, claim)
			Installing(h, "sda")
			Written(h)
			Joined(h, "n1")
		}, v1alpha1.HostJoined},
		"failed": {host(0, true), func(h *v1alpha1.Host) {
			Claim(h, claim)
			Installing(h, "sda")
			Failed(h, "disk error")
		}, v1alpha1.HostFailed},
		"released after use": {host(time.Hour, true), func(h *v1alpha1.Host) {
			Claim(h, claim)
			Installing(h, "sda")
			Written(h)
			Release(h)
		}, v1alpha1.HostReleasing},
		"released before anything happened": {host(0, true), func(h *v1alpha1.Host) {
			Claim(h, claim)
			Release(h)
		}, v1alpha1.HostAvailable},
		"released and wiped": {host(0, true), func(h *v1alpha1.Host) {
			Claim(h, claim)
			Installing(h, "sda")
			Release(h)
			Wiped(h)
		}, v1alpha1.HostAvailable},
		"released, wiping not wanted": {host(time.Hour, true), func(h *v1alpha1.Host) {
			h.Spec.WipeOnRelease = &no
			Claim(h, claim)
			Installing(h, "sda")
			Release(h)
		}, v1alpha1.HostOffline},
	} {
		t.Run(name, func(t *testing.T) {
			if c.do != nil {
				c.do(c.host)
			}
			SetPhase(c.host, now)
			if c.host.Status.Phase != c.want {
				t.Errorf("got %s (%s), want %s", c.host.Status.Phase, c.host.Status.Message, c.want)
			}
			if c.host.Status.Message == "" {
				t.Error("every phase needs a message")
			}
			if SetPhase(c.host, now) {
				t.Error("a second look must not change anything")
			}
		})
	}
}

// A late or a false report must not turn a host that has nothing to do with it into another state.
func TestReportsNeedTheRightState(t *testing.T) {
	h := host(0, true)
	Written(h)
	Failed(h, "x")
	if len(h.Status.Conditions) != 0 {
		t.Errorf("a host without a claim took a report: %v", h.Status.Conditions)
	}
	Claim(h, claim)
	Written(h)
	if InstallReason(h) != ReasonClaimed {
		t.Error("a disk cannot be written before the installation began")
	}
	Installing(h, "sda")
	Progress(h, 400)
	if h.Status.Progress != 100 {
		t.Errorf("progress %d", h.Status.Progress)
	}
}

func TestChooseDisk(t *testing.T) {
	gb := func(n int64) resource.Quantity { return *resource.NewQuantity(n*1_000_000_000, resource.DecimalSI) }
	inventory := &v1alpha1.HostInventory{Disks: []v1alpha1.HostDisk{
		{Name: "sdb", Size: gb(32), Removable: true},
		{Name: "sda", ByID: "/dev/disk/by-id/ata-BIG", Size: gb(4000),
			Aliases: []string{"/dev/disk/by-id/wwn-0x5000c500a1b2c3d4", "/dev/disk/by-path/pci-0000:00:1f.2-ata-1"}},
		{Name: "nvme0n1", ByID: "/dev/disk/by-id/nvme-X", Size: gb(500), HasData: true, Aliases: []string{"/dev/disk/by-id/nvme-eui.0011"}},
		{Name: "mmcblk0", Size: gb(8)},
	}}
	for name, c := range map[string]struct {
		wanted []string
		want   string
		err    string
	}{
		"empty before small with data":   {nil, "sda", ""},
		"with data on purpose":           {[]string{"nvme0n1"}, "nvme0n1", ""},
		"by ID":                          {[]string{"/dev/disk/by-id/ata-BIG"}, "sda", ""},
		"by path":                        {[]string{"/dev/sda", ""}, "sda", ""},
		"by another of its IDs":          {[]string{"/dev/disk/by-id/wwn-0x5000c500a1b2c3d4"}, "sda", ""},
		"by an ID without its directory": {[]string{"wwn-0x5000c500a1b2c3d4"}, "sda", ""},
		"by where it is plugged in":      {[]string{"/dev/disk/by-path/pci-0000:00:1f.2-ata-1"}, "sda", ""},
		"two names of one disk":          {[]string{"/dev/disk/by-id/ata-BIG", "/dev/disk/by-id/wwn-0x5000c500a1b2c3d4"}, "sda", ""},
		"two names of two disks":         {[]string{"/dev/disk/by-id/nvme-eui.0011", "/dev/disk/by-id/wwn-0x5000c500a1b2c3d4"}, "", "different disks"},
		"an ID no disk has":              {[]string{"/dev/disk/by-id/wwn-0x1"}, "", "no disk"},
		"by name, removable on purpose":  {[]string{"sdb"}, "sdb", ""},
		"the same disk twice":            {[]string{"sda", "/dev/disk/by-id/ata-BIG"}, "sda", ""},
		"host and pool disagree":         {[]string{"sda", "nvme0n1"}, "", "different disks"},
		"missing: never another instead": {[]string{"sdz"}, "", "no disk sdz"},
		"a partition is not a disk":      {[]string{"/dev/sda1"}, "", "no disk"},
		"too small":                      {[]string{"mmcblk0"}, "", "smaller"},
	} {
		t.Run(name, func(t *testing.T) {
			d, err := ChooseDisk(inventory, c.wanted...)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("error %v, want %q", err, c.err)
				}
				return
			}
			if err != nil || d.Name != c.want {
				t.Errorf("got %s, %v; want %s", d.Name, err, c.want)
			}
		})
	}
	for name, c := range map[string]struct {
		disks []v1alpha1.HostDisk
		want  string
	}{
		"a USB stick is never chosen on its own": {inventory.Disks[:1], ""},
		"the smallest of the empty ones":         {[]v1alpha1.HostDisk{{Name: "sda", Size: gb(900)}, {Name: "sdb", Size: gb(500)}}, "sdb"},
		"equal disks: the ID, not the name":      {[]v1alpha1.HostDisk{{Name: "sda", ByID: "/dev/disk/by-id/b", Size: gb(500)}, {Name: "sdb", ByID: "/dev/disk/by-id/a", Size: gb(500)}}, "sdb"},
		"the only disk, with data":               {[]v1alpha1.HostDisk{{Name: "sda", Size: gb(500), HasData: true}}, "sda"},
		"two with data: a person decides":        {[]v1alpha1.HostDisk{{Name: "sda", Size: gb(500), HasData: true}, {Name: "sdb", Size: gb(900), HasData: true}}, ""},
	} {
		if d, err := ChooseDisk(&v1alpha1.HostInventory{Disks: c.disks}); (err == nil) != (c.want != "") || d.Name != c.want {
			t.Errorf("%s: got %q, %v", name, d.Name, err)
		}
	}
}
