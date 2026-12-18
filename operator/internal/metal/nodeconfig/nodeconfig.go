// Package nodeconfig makes the Ignition config of an installed node: Fedora CoreOS that installs CRI-O, kubelet
// and kubeadm of the pool's version, restarts once and joins its hosted cluster.
package nodeconfig

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/cloudconfig"
	"github.com/kalik1/cloister/operator/internal/metal/ignition"
)

//go:embed install.sh
var installScript string

//go:embed join.sh
var joinScript string

const (
	installPath = "/usr/local/bin/cloister-node-install"
	joinPath    = "/usr/local/bin/cloister-node-join"
)

const installUnit = `[Unit]
Description=Install Kubernetes (Cloister)
Wants=network-online.target
After=network-online.target
ConditionPathExists=!/var/lib/cloister/installed
StartLimitIntervalSec=0

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=` + installPath + `
Restart=on-failure
RestartSec=30
TimeoutStartSec=30min
StandardOutput=journal+console
StandardError=journal+console

[Install]
WantedBy=multi-user.target
`

const joinUnit = `[Unit]
Description=Join the hosted cluster (Cloister)
Wants=network-online.target
After=network-online.target cloister-install.service crio.service
ConditionPathExists=/var/lib/cloister/installed
ConditionPathExists=!` + cloudconfig.DonePath + `
StartLimitIntervalSec=0

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=` + joinPath + `
Restart=on-failure
RestartSec=30
TimeoutStartSec=15min
StandardOutput=journal+console
StandardError=journal+console

[Install]
WantedBy=multi-user.target
`

var version = regexp.MustCompile(`^v?((1\.[0-9]+)\.[0-9]+)$`)

// Options of a node.
type Options struct {
	// KubernetesVersion of the pool, as v1.36.7.
	KubernetesVersion string
	// Hostname and name of the node.
	Hostname string
	// SSHUser gets SSHAuthorizedKeys. Empty: core.
	SSHUser           string
	SSHAuthorizedKeys []string
	// Network is a static address. Nil: DHCP.
	Network *v1alpha1.HostNetwork
}

// Render makes the config. bootstrap has its placeholders filled in already.
func Render(bootstrap *cloudconfig.Config, o Options) ([]byte, error) {
	v := version.FindStringSubmatch(o.KubernetesVersion)
	if v == nil {
		return nil, fmt.Errorf("Kubernetes version %q: write it as v1.36.7", o.KubernetesVersion)
	}
	base, err := bootstrap.Ignition(cloudconfig.IgnitionOptions{
		Hostname: o.Hostname, SSHUser: o.SSHUser, SSHAuthorizedKeys: o.SSHAuthorizedKeys, WithoutUnit: true,
	})
	if err != nil {
		return nil, err
	}
	c, err := ignition.Parse(base)
	if err != nil {
		return nil, err
	}
	if err := c.AddNetwork(o.Network); err != nil {
		return nil, err
	}

	packages := strings.Join([]string{"kubelet-" + v[1], "kubeadm-" + v[1], "cri-o"}, " ")
	c.AddFile("/etc/yum.repos.d/cloister.repo", 0o644, repositoryFile(v[2]))
	c.AddFile(installPath, 0o755, strings.NewReplacer(
		"@PACKAGES@", packages, "@KEY_DIR@", keyDir, "@KEYS@", fetchKeys(v[2])).Replace(installScript))
	c.AddFile(joinPath, 0o755, strings.NewReplacer(
		"@SCRIPT@", cloudconfig.ScriptPath, "@DONE@", cloudconfig.DonePath).Replace(joinScript))
	c.AddUnit("cloister-install.service", installUnit)
	c.AddUnit("cloister-join.service", joinUnit)

	c.AddFile("/etc/modules-load.d/cloister.conf", 0o644, "overlay\nbr_netfilter\n")
	c.AddFile("/etc/sysctl.d/90-cloister.conf", 0o644,
		"net.ipv4.ip_forward = 1\nnet.ipv6.conf.all.forwarding = 1\nnet.bridge.bridge-nf-call-iptables = 1\nnet.bridge.bridge-nf-call-ip6tables = 1\n")
	// /usr is read-only here, and the kubelet's default place for these plug-ins is in it.
	c.AddFile("/etc/sysconfig/kubelet", 0o644, "KUBELET_EXTRA_ARGS=--volume-plugin-dir=/var/lib/kubelet/volumeplugins\n")
	// Nodes are replaced, not updated in place: an update that restarts the machine on its own would take the
	// node away without a drain.
	c.AddFile("/etc/zincati/config.d/90-cloister.toml", 0o644, "[updates]\nenabled = false\n")
	return c.JSON()
}
