// Package netboot knows what a machine needs to start from the network: which file each kind of firmware takes, what
// the DHCP server of the network has to say for it, and where the files come from. The boot server, the console and
// the documentation all take it from here.
//
// Cloister answers no DHCP request itself. The owner of the network sets these values by hand.
package netboot

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Files of a network start. The loaders are iPXE's, the scripts are made by the boot server.
const (
	Shim = "ipxe-shim.efi"
	UEFI = "ipxe.efi"
	BIOS = "undionly.kpxe"
	// Script is what iPXE gets from the DHCP server: it leads to the boot media's own script.
	Script = "cloister.ipxe"
	// AutoScript is the same under the name that iPXE looks for beside itself, without a word of the DHCP server.
	AutoScript = "autoexec.ipxe"

	x86, arm = "x86_64", "aarch64"
)

// Firmware is one way of a machine to start from the network, and what its DHCP request gets for an answer.
type Firmware struct {
	Name         string
	Architecture string
	// ClientArch are the numbers this firmware sends in DHCP option 93.
	ClientArch []int
	// BootFile is option 67: the name on the TFTP server or, with HTTP, in the boot server's folder.
	BootFile string
	// HTTP: the firmware takes the file from the boot server, and there is no TFTP server.
	HTTP bool
	// tag is its name in the example for dnsmasq.
	tag string
}

// firmwares is the one table of which file belongs to which firmware. The shim has a signature that firmware with
// Secure Boot takes, and starts ipxe.efi beside it. It is right without Secure Boot too.
var firmwares = []Firmware{
	{Name: "BIOS", Architecture: x86, ClientArch: []int{0}, BootFile: BIOS, tag: "bios"},
	{Name: "UEFI, with or without Secure Boot", Architecture: x86, ClientArch: []int{7, 9}, BootFile: Shim, tag: "uefi"},
	{Name: "UEFI HTTP Boot, with or without Secure Boot", Architecture: x86, ClientArch: []int{16}, BootFile: Shim, HTTP: true, tag: "uefihttp"},
	{Name: "UEFI, with or without Secure Boot", Architecture: arm, ClientArch: []int{11}, BootFile: Shim, tag: "uefi"},
	{Name: "UEFI HTTP Boot, with or without Secure Boot", Architecture: arm, ClientArch: []int{19}, BootFile: Shim, HTTP: true, tag: "uefihttp"},
}

// Firmwares are those of an architecture, in Fedora's spelling.
func Firmwares(architecture string) []Firmware {
	var out []Firmware
	for _, f := range firmwares {
		if f.Architecture == architecture {
			out = append(out, f)
		}
	}
	return out
}

// Rule is one line of what to set in the DHCP server.
type Rule struct {
	// Client is who asks: a kind of firmware, or iPXE after it was loaded.
	Client string `json:"client"`
	// Match is how the DHCP server knows it.
	Match string `json:"match"`
	// BootFile is option 67.
	BootFile string `json:"bootFile"`
	// Also is what the answer needs beside it.
	Also string `json:"also"`
}

const (
	alsoTFTP = "The address of your TFTP server: option 66, or \"next server\""
	alsoHTTP = "Option 60 = HTTPClient. No TFTP server"
)

// Rules are the values for a DHCP server. folder is the address of the boot server's folder for a boot media.
func Rules(architecture, folder string) []Rule {
	var tftp, http []Rule
	for _, f := range Firmwares(architecture) {
		numbers := make([]string, len(f.ClientArch))
		for i, n := range f.ClientArch {
			numbers[i] = strconv.Itoa(n)
		}
		r := Rule{Client: f.Name, Match: "Option 93 is " + strings.Join(numbers, " or "), BootFile: f.BootFile, Also: alsoTFTP}
		if f.HTTP {
			r.BootFile, r.Also = folder+f.BootFile, alsoHTTP
			http = append(http, r)
			continue
		}
		tftp = append(tftp, r)
	}
	tftp = append(tftp, Rule{Client: "iPXE, once it is loaded", Match: "Option 77 (user class) is iPXE", BootFile: Script, Also: alsoTFTP})
	return append(tftp, http...)
}

// TFTPFiles are the files that belong on the TFTP server for an architecture, all in its top folder.
func TFTPFiles(architecture string) []string {
	var out []string
	for _, l := range Pinned.Loaders {
		if l.Architecture == architecture {
			out = append(out, l.Name)
		}
	}
	return append(out, Script)
}

// exampleNetwork is for a reader to change: these addresses are reserved for documentation.
const exampleNetwork = "dhcp-range=192.0.2.50,192.0.2.60,1h\ndhcp-option=option:router,192.0.2.1\n"

// tftpRoot is the TFTP server's folder in the examples.
const tftpRoot = "/srv/tftp"

// DnsmasqTFTP is a whole configuration of dnsmasq as the DHCP and TFTP server of a network.
func DnsmasqTFTP(architecture string) string {
	var match, boot strings.Builder
	for _, f := range Firmwares(architecture) {
		if f.HTTP {
			continue
		}
		for _, n := range f.ClientArch {
			fmt.Fprintf(&match, "dhcp-match=set:%s,option:client-arch,%d\n", f.tag, n)
		}
		fmt.Fprintf(&boot, "dhcp-boot=tag:%s,tag:!ipxe,%s\n", f.tag, f.BootFile)
	}
	return exampleNetwork + "enable-tftp\ntftp-root=" + tftpRoot + "\ndhcp-userclass=set:ipxe,iPXE\n" +
		match.String() + boot.String() + "dhcp-boot=tag:ipxe," + Script + "\n"
}

// DnsmasqHTTP is the same for UEFI HTTP Boot, without a TFTP server.
func DnsmasqHTTP(architecture, folder string) string {
	var b strings.Builder
	b.WriteString(exampleNetwork)
	for _, f := range Firmwares(architecture) {
		if !f.HTTP {
			continue
		}
		for _, n := range f.ClientArch {
			fmt.Fprintf(&b, "dhcp-match=set:%s,option:client-arch,%d\n", f.tag, n)
		}
		fmt.Fprintf(&b, "dhcp-option-force=tag:%s,option:vendor-class,HTTPClient\ndhcp-boot=tag:%s,%s%s\n", f.tag, f.tag, folder, f.BootFile)
	}
	return b.String()
}

// FetchFiles is the command that fills the TFTP server's folder, and checks what came: the way is plain HTTP.
func FetchFiles(architecture, folder string) string {
	var sums strings.Builder
	for _, l := range Pinned.Loaders {
		if l.Architecture == architecture {
			fmt.Fprintf(&sums, "%s  %s\n", l.SHA256, l.Name)
		}
	}
	return "cd " + tftpRoot + "\ncurl -fO '" + folder + "{" + strings.Join(TFTPFiles(architecture), ",") + "}'\nsha256sum -c <<'EOF'\n" + sums.String() + "EOF\n"
}

// Served tells whether a name is a file of the boot server's folder for an architecture.
func Served(architecture, name string) bool {
	return name == AutoScript || slices.Contains(TFTPFiles(architecture), name)
}

// Guide is the part of the documentation that is made from the table. docs/bare-metal.md holds it as it is here.
func Guide(architecture, folder string) string {
	var b strings.Builder
	b.WriteString("| Who asks | How the DHCP server knows it | Boot file (option 67) | Also |\n|---|---|---|---|\n")
	for _, r := range Rules(architecture, folder) {
		fmt.Fprintf(&b, "| %s | %s | `%s` | %s |\n", r.Client, r.Match, r.BootFile, r.Also)
	}
	return b.String()
}
