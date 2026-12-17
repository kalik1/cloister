package infra

import "github.com/kalik1/cloister/operator/internal/cloudconfig"

// podInit is the first process of a node pod. Its path ends in /sbin/init on purpose: that is how CRI-O recognises a
// container that runs systemd, and gives it tmpfs on /run and a writable cgroup tree of its own, with no privilege
// and no setting on the host.
//
// It refuses to go on when the pod got no user namespace. The API server of an old cluster drops the field
// hostUsers without a word, and root here would then be root of the host.
const podInit = `#!/bin/bash
set -u
stop() {
  echo "cloister: $1" | tee /dev/termination-log >&2
  exit 1
}

if [ "${1:-}" != stage2 ]; then
  read -r _ host _ < /proc/self/uid_map
  [ "$host" != 0 ] || stop "this pod has no user namespace: the cluster does not support hostUsers: false. Node pods do not run without it"
  [ -w /sys/fs/cgroup/cgroup.procs ] || stop "the cgroups of this pod are read-only. CRI-O makes them writable by itself; containerd (2.1 or newer) needs cgroup_writable = true for its runtime"
  # The image's own preparation: shared mounts, machine ID, containerd settings for a user namespace.
  exec /usr/local/bin/entrypoint /cloister/sbin/init stage2
fi

sysctl -qw net.ipv4.ip_forward=1 || stop "cannot turn on IP forwarding in the pod's network namespace"
# The image may choose the legacy iptables when both are empty; its kernel modules are often not loaded on the host.
update-alternatives --set iptables /usr/sbin/iptables-nft >/dev/null 2>&1
update-alternatives --set ip6tables /usr/sbin/ip6tables-nft >/dev/null 2>&1

# The kubelet sees the whole host. What the pod may not use is declared as reserved, so that the node offers the
# pod's limits and the hosted scheduler does not fill it with the host's size.
over() { [ "$1" -gt "$2" ] && echo $(( $1 - $2 )) || echo 0; }
read -r quota period < /sys/fs/cgroup/cpu.max
cpus=$(( $(nproc) * 1000 )); cpu="$cpus"; [ "$quota" = max ] || cpu=$(( quota * 1000 / period ))
memory=$(awk '/^MemTotal:/ {print $2 * 1024}' /proc/meminfo); limit=$(cat /sys/fs/cgroup/memory.max); [ "$limit" != max ] || limit="$memory"
# The kubelet itself keeps a tenth of the file system free.
disk=$(( $(stat -f -c '%b * %S' /var) * 9 / 10 ))
cat > /etc/default/kubelet <<EOF
KUBELET_EXTRA_ARGS=--feature-gates=KubeletInUserNamespace=true --runtime-cgroups=/system.slice/containerd.service --system-reserved=cpu=$(over "$cpus" "$cpu")m,memory=$(over "$memory" "$limit"),ephemeral-storage=$(over "$disk" "$CLOISTER_DISK_BYTES")
EOF

install -m 0644 /cloister/` + cloudconfig.UnitName + ` /etc/systemd/system/` + cloudconfig.UnitName + `
mkdir -p /etc/systemd/system/multi-user.target.wants /var/lib/cloister
ln -sf ../` + cloudconfig.UnitName + ` /etc/systemd/system/multi-user.target.wants/` + cloudconfig.UnitName + `
exec /sbin/init
`

// podUnit joins the node once. The marker is on the node's disk, so a restarted pod goes on as the node it was. A
// join that failed halfway leaves files that stop the next one: kubeadm reset clears them. The output also goes to
// the pod's log.
const podUnit = `[Unit]
Description=Join the hosted cluster (Cloister)
Wants=containerd.service
After=containerd.service
ConditionPathExists=!` + cloudconfig.DonePath + `
StartLimitIntervalSec=0

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStartPre=-/bin/bash -c '[ ! -e /etc/kubernetes/pki/ca.crt ] || kubeadm reset --force'
ExecStart=/bin/bash /cloister/bootstrap.sh
ExecStartPost=/bin/touch ` + cloudconfig.DonePath + `
Restart=on-failure
RestartSec=15
StandardOutput=journal+console
StandardError=journal+console
`

// podSeed fills the node's disk with the image's /var the first time, without the images it carries: they are the
// parts of a control plane this node does not run.
const podSeed = `[ -e /state/var/lib ] && exit 0
mkdir -p /state/new /state/etc-kubernetes &&
tar -C /var --exclude=./lib/containerd --exclude=./cache -cf - . | tar -C /state/new -xpf - &&
rm -rf /state/var && mv /state/new /state/var`

// podBootstrap is the content of a node pod's Secret.
func podBootstrap(m Machine) (map[string][]byte, error) {
	script, err := m.Bootstrap.Replace(m.ProviderID(), m.Name).Script()
	if err != nil {
		return nil, invalidf("%v", err)
	}
	return map[string][]byte{"init": []byte(podInit), "unit": []byte(podUnit), "bootstrap.sh": script}, nil
}
