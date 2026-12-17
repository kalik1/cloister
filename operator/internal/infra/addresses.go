package infra

import (
	"net/netip"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
)

// addresses are a node's name and usable IPs, as Cluster API wants them. Link-local ones are of no use to others.
func addresses(hostname string, ips []string) []infrav1.MachineAddress {
	var out []infrav1.MachineAddress
	for _, s := range ips {
		ip, err := netip.ParseAddr(s)
		if err != nil || ip.IsLinkLocalUnicast() || ip.IsLoopback() || ip.IsUnspecified() {
			continue
		}
		out = append(out, infrav1.MachineAddress{Type: "InternalIP", Address: ip.String()})
	}
	if len(out) == 0 {
		return nil
	}
	return append(out, infrav1.MachineAddress{Type: "Hostname", Address: hostname})
}
