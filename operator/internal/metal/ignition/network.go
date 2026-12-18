package ignition

import (
	"fmt"
	"net"
	"net/netip"
	"strings"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// AddNetwork gives the machine a static address, as a NetworkManager profile. An empty interface matches any
// network card: the caller fills it in when it knows the machine's cards.
func (c *Config) AddNetwork(n *v1alpha1.HostNetwork) error {
	if n == nil {
		return nil
	}
	address, err := netip.ParsePrefix(n.Address)
	if err != nil {
		return fmt.Errorf("network address %q: write it with its prefix, as 192.0.2.10/24", n.Address)
	}
	// A value with a line break would add settings of its own to the profile.
	if strings.ContainsAny(n.Interface, "\r\n[]=") {
		return fmt.Errorf("network interface %q is not a name or a MAC address", n.Interface)
	}
	parent, match := "", ""
	if mac, err := net.ParseMAC(n.Interface); err == nil {
		match = "\n[ethernet]\nmac-address=" + strings.ToUpper(mac.String()) + "\n"
		parent = strings.ToUpper(mac.String())
	} else if n.Interface != "" {
		match = "interface-name=" + n.Interface + "\n"
		parent = n.Interface
	}

	var ip strings.Builder
	fmt.Fprintf(&ip, "method=manual\naddress1=%s", address)
	if n.Gateway != "" {
		gw, err := netip.ParseAddr(n.Gateway)
		if err != nil {
			return fmt.Errorf("network gateway %q is not an IP address", n.Gateway)
		}
		ip.WriteString("," + gw.String())
	}
	ip.WriteString("\n")
	if len(n.DNS) > 0 {
		ip.WriteString("dns=")
		for _, d := range n.DNS {
			a, err := netip.ParseAddr(d)
			if err != nil {
				return fmt.Errorf("DNS server %q is not an IP address", d)
			}
			ip.WriteString(a.String() + ";")
		}
		ip.WriteString("\n")
	}
	family, other := "ipv4", "ipv6"
	if address.Addr().Is6() {
		family, other = other, family
	}
	addresses := fmt.Sprintf("\n[%s]\n%s\n[%s]\nmethod=%s\n", family, ip.String(), other,
		map[string]string{"ipv4": "disabled", "ipv6": "link-local"}[other])

	const dir = "/etc/NetworkManager/system-connections/"
	if n.VLAN == 0 {
		c.AddFile(dir+"cloister.nmconnection", 0o600,
			"[connection]\nid=cloister\ntype=ethernet\nautoconnect-priority=100\n"+match+addresses)
		return nil
	}
	if n.VLAN < 1 || n.VLAN > 4094 {
		return fmt.Errorf("VLAN %d: the number goes from 1 to 4094", n.VLAN)
	}
	if parent == "" {
		return fmt.Errorf("a VLAN needs the interface it runs on: set network.interface to a name or a MAC address")
	}
	c.AddFile(dir+"cloister-port.nmconnection", 0o600,
		"[connection]\nid=cloister-port\ntype=ethernet\nautoconnect-priority=100\n"+match+
			"\n[ipv4]\nmethod=disabled\n\n[ipv6]\nmethod=disabled\n")
	vlan := fmt.Sprintf("\n[vlan]\nid=%d\nflags=1\n", n.VLAN)
	if strings.HasPrefix(match, "\n[ethernet]") {
		vlan += match // NetworkManager finds the parent by its MAC address
	} else {
		vlan += "parent=" + parent + "\n"
	}
	c.AddFile(dir+"cloister.nmconnection", 0o600,
		fmt.Sprintf("[connection]\nid=cloister\ntype=vlan\ninterface-name=vlan%d\nautoconnect-priority=100\n", n.VLAN)+vlan+addresses)
	return nil
}
