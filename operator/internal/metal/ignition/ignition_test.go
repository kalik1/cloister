package ignition

import (
	"encoding/base64"
	"strings"
	"testing"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func content(t *testing.T, c *Config, path string) string {
	t.Helper()
	if c.Storage == nil {
		return ""
	}
	for _, f := range c.Storage.Files {
		if f.Path == path {
			b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(f.Contents.Source, "data:;base64,"))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	return ""
}

func TestAddNetwork(t *testing.T) {
	for name, c := range map[string]struct {
		in   v1alpha1.HostNetwork
		want []string
		bad  bool
	}{
		"any card": {in: v1alpha1.HostNetwork{Address: "192.0.2.10/24", Gateway: "192.0.2.1", DNS: []string{"192.0.2.2", "192.0.2.3"}},
			want: []string{"type=ethernet", "address1=192.0.2.10/24,192.0.2.1\n", "dns=192.0.2.2;192.0.2.3;\n", "[ipv6]\nmethod=link-local"}},
		"by MAC":                {in: v1alpha1.HostNetwork{Interface: "52:54:00:aa:bb:cc", Address: "192.0.2.10/24"}, want: []string{"[ethernet]\nmac-address=52:54:00:AA:BB:CC"}},
		"IPv6":                  {in: v1alpha1.HostNetwork{Interface: "eno1", Address: "2001:db8::2/64"}, want: []string{"interface-name=eno1", "[ipv6]\nmethod=manual", "[ipv4]\nmethod=disabled"}},
		"VLAN":                  {in: v1alpha1.HostNetwork{Interface: "eno1", Address: "192.0.2.10/24", VLAN: 20}, want: []string{"type=vlan", "parent=eno1", "id=20"}},
		"VLAN needs a parent":   {in: v1alpha1.HostNetwork{Address: "192.0.2.10/24", VLAN: 20}, bad: true},
		"no prefix":             {in: v1alpha1.HostNetwork{Address: "192.0.2.10"}, bad: true},
		"settings in the name":  {in: v1alpha1.HostNetwork{Interface: "a\n[ipv4]", Address: "192.0.2.10/24"}, bad: true},
		"a gateway that is not": {in: v1alpha1.HostNetwork{Address: "192.0.2.10/24", Gateway: "x\ny"}, bad: true},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := New()
			err := cfg.AddNetwork(&c.in)
			if (err != nil) != c.bad {
				t.Fatalf("error %v", err)
			}
			got := content(t, cfg, "/etc/NetworkManager/system-connections/cloister.nmconnection")
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("%q is missing in\n%s", w, got)
				}
			}
		})
	}
}
