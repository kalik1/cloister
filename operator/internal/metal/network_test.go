package metal

import (
	"encoding/base64"
	"strings"
	"testing"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/ignition"
)

// profile renders the node's config as the driver does and returns its NetworkManager profile.
func profile(t *testing.T, h *v1alpha1.Host) string {
	t.Helper()
	p, err := parseParameters([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := render(node(t, "m1", `{}`), p, h)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ignition.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range c.Storage.Files {
		if f.Path == "/etc/NetworkManager/system-connections/cloister.nmconnection" {
			b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(f.Contents.Source, "data:;base64,"))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	return ""
}

// A server has a card for management and one for the nodes. The node's fixed address must go to the card the machine
// reached Cloister with, not to the one that comes up first.
func TestFixedAddressGoesToTheUplink(t *testing.T) {
	cards := func(uplink int) []v1alpha1.HostNIC {
		n := []v1alpha1.HostNIC{
			{Name: "eno1", MAC: "52:54:00:00:00:01", LinkUp: true, Addresses: []string{"198.51.100.9"}},
			{Name: "ens1f0", MAC: "52:54:00:00:00:02", LinkUp: true, Addresses: []string{"10.0.5.77"}},
		}
		if uplink >= 0 {
			n[uplink].Uplink = true
		}
		return n
	}
	fixed := v1alpha1.HostNetwork{Address: "10.0.5.20/24", Gateway: "10.0.5.1"}
	for name, c := range map[string]struct {
		network v1alpha1.HostNetwork
		uplink  int
		want    string
		not     string
	}{
		"no card named":                       {fixed, 1, "mac-address=52:54:00:00:00:02\n", "interface-name="},
		"no card named, the first is the one": {fixed, 0, "mac-address=52:54:00:00:00:01\n", "00:02"},
		"a card named":                        {v1alpha1.HostNetwork{Address: fixed.Address, Interface: "eno1"}, 1, "interface-name=eno1\n", "mac-address="},
		"an inventory that does not say":      {fixed, -1, "address1=10.0.5.20/24,10.0.5.1\n", "mac-address="},
		"a VLAN on the card that reached us":  {v1alpha1.HostNetwork{Address: fixed.Address, VLAN: 30}, 1, "mac-address=52:54:00:00:00:02\n", "parent="},
	} {
		t.Run(name, func(t *testing.T) {
			h := freeHost("one", 8, "32Gi", func(h *v1alpha1.Host) {
				h.Spec.Network = &c.network
				h.Status.Inventory.NICs = cards(c.uplink)
			})
			if why := unfit(h, claimOf(node(t, "m1", `{}`)), parameters{}, h.Status.LastSeen.Time); why != "" {
				t.Fatalf("no pool would take it: %s", why)
			}
			got := profile(t, h)
			if !strings.Contains(got, c.want) || strings.Contains(got, c.not) {
				t.Errorf("want %q and not %q in:\n%s", c.want, c.not, got)
			}
			if h.Spec.Network.Interface != c.network.Interface {
				t.Error("the host's own settings were changed")
			}
		})
	}
	// Without a card to run on, a VLAN still cannot be made.
	h := freeHost("one", 8, "32Gi", func(h *v1alpha1.Host) {
		h.Spec.Network = &v1alpha1.HostNetwork{Address: fixed.Address, VLAN: 30}
		h.Status.Inventory.NICs = cards(-1)
	})
	if why := unfit(h, claimOf(node(t, "m1", `{}`)), parameters{}, h.Status.LastSeen.Time); !strings.Contains(why, "VLAN") {
		t.Errorf("a VLAN on no card: %q", why)
	}
}
