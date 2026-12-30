package bootserver

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"regexp"
	"slices"
	"strings"
	"unicode"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

const (
	maxText  = 128
	maxItems = 64
	// maxAliases is more names than one disk has.
	maxAliases = 16
)

var (
	deviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9!_.:-]{0,63}$`)
	diskID     = regexp.MustCompile(`^/dev/disk/by-(id|path)/[a-zA-Z0-9][a-zA-Z0-9+=@#,_.:-]{0,250}$`)
)

// hostName derives the Host's name from the hardware, so that a machine finds its own entry again after every
// start. The network card is part of it: cheap boards share one UUID and "To be filled by O.E.M." as their serial
// number.
func hostName(i *v1alpha1.HostInventory) (string, error) {
	var macs []string
	for _, n := range i.NICs {
		macs = append(macs, n.MAC)
	}
	if len(macs) == 0 {
		return "", refuse(400, "the machine has no network card Cloister can tell it by")
	}
	slices.Sort(macs)
	sum := sha256.Sum256([]byte(strings.Join([]string{"host/v1", strings.ToLower(i.SystemUUID), i.SerialNumber, macs[0]}, "\n")))
	return "host-" + hex.EncodeToString(sum[:5]), nil
}

// clean makes a report fit for the API and for a screen: a machine is a stranger until it is approved, and after
// that its programs may still lie.
func clean(in v1alpha1.HostInventory) v1alpha1.HostInventory {
	out := v1alpha1.HostInventory{
		Manufacturer: text(in.Manufacturer), Product: text(in.Product), SerialNumber: text(in.SerialNumber),
		SystemUUID: text(in.SystemUUID), CPUModel: text(in.CPUModel), CPUs: max(in.CPUs, 0), Virtual: in.Virtual,
	}
	if in.Memory.Sign() > 0 {
		out.Memory = in.Memory
	}
	if in.Architecture == "amd64" || in.Architecture == "arm64" {
		out.Architecture = in.Architecture
	}
	if in.Firmware == "UEFI" || in.Firmware == "BIOS" {
		out.Firmware = in.Firmware
	}
	for _, d := range in.Disks[:min(len(in.Disks), maxItems)] {
		if !deviceName.MatchString(d.Name) || d.Size.Sign() <= 0 {
			continue
		}
		if !diskID.MatchString(d.ByID) {
			d.ByID = ""
		}
		aliases := d.Aliases[:min(len(d.Aliases), maxAliases)]
		d.Aliases = nil
		for _, a := range aliases {
			if diskID.MatchString(a) {
				d.Aliases = append(d.Aliases, a)
			}
		}
		d.Model, d.Kind, d.Serial = text(d.Model), text(d.Kind), text(d.Serial)
		out.Disks = append(out.Disks, d)
	}
	uplink := false
	for _, n := range in.NICs[:min(len(in.NICs), maxItems)] {
		mac, err := net.ParseMAC(n.MAC)
		if !deviceName.MatchString(n.Name) || err != nil {
			continue
		}
		n.MAC, n.SpeedMbps = mac.String(), max(n.SpeedMbps, 0)
		// A machine reaches Cloister through one card.
		n.Uplink, uplink = n.Uplink && !uplink, uplink || n.Uplink
		addresses := n.Addresses[:min(len(n.Addresses), 16)]
		n.Addresses = nil
		for _, a := range addresses {
			if net.ParseIP(a) != nil {
				n.Addresses = append(n.Addresses, a)
			}
		}
		out.NICs = append(out.NICs, n)
	}
	for _, g := range in.GPUs[:min(len(in.GPUs), maxItems)] {
		if t := text(g); t != "" {
			out.GPUs = append(out.GPUs, t)
		}
	}
	return out
}

func text(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText])
	}
	return strings.TrimSpace(s)
}
