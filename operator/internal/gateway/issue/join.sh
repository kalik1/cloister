#!/usr/bin/env bash
# Made by Cloister. Prepares this machine and joins it to the hosted cluster "@CLUSTER@" as a node.
# It installs containerd, kubelet and kubeadm @VERSION@, and turns swap off.
# For Ubuntu, Debian, Fedora, RHEL, CentOS Stream, Rocky Linux and AlmaLinux. Run it as root.
# It holds a token that works until @EXPIRES@: do not share it.
set -euo pipefail

CLUSTER='@CLUSTER@'
ENDPOINT='@ENDPOINT@'
TOKEN='@TOKEN@'
CA_HASH='@CA_HASH@'
KUBERNETES_VERSION='@VERSION@'
KUBERNETES_MINOR='@MINOR@'

say() { printf '\n==> %s\n' "$*"; }
fail() { printf '\nError: %s\n' "$*" >&2; exit 1; }

check_machine() {
  [ "$(id -u)" -eq 0 ] || fail "run this script as root (sudo bash join.sh)"
  [ ! -e /etc/kubernetes/kubelet.conf ] || fail "this machine is already a node. To use it again, run: kubeadm reset"
  case "$(uname -m)" in
    x86_64 | aarch64) ;;
    *) fail "this processor ($(uname -m)) is not supported: use x86_64 or aarch64" ;;
  esac
  [ -r /etc/os-release ] || fail "this system has no /etc/os-release"
  # shellcheck disable=SC1091
  . /etc/os-release
  case "$ID" in
    ubuntu | debian) FAMILY=debian DOCKER_REPO="$ID" ;;
    fedora) FAMILY=redhat DOCKER_REPO=fedora ;;
    rhel | centos | rocky | almalinux) FAMILY=redhat DOCKER_REPO=centos ;;
    *) fail "this system ($ID) is not supported: use Ubuntu, Debian, Fedora or a RHEL family system" ;;
  esac
}

# The kubelet wants swap off, also after a restart.
disable_swap() {
  say "Turning swap off"
  swapoff -a
  sed -i -E '/^[^#].*[[:space:]]swap[[:space:]]/s/^/# Turned off by Cloister: /' /etc/fstab
  if [ -e /usr/lib/systemd/zram-generator.conf ]; then
    # An empty file here turns off the compressed swap of Fedora.
    : >/etc/systemd/zram-generator.conf
  fi
}

prepare_network() {
  say "Preparing the kernel for pod networking"
  printf 'overlay\nbr_netfilter\n' >/etc/modules-load.d/cloister.conf
  modprobe overlay
  modprobe br_netfilter
  cat >/etc/sysctl.d/90-cloister.conf <<'SYSCTL'
net.bridge.bridge-nf-call-iptables = 1
net.bridge.bridge-nf-call-ip6tables = 1
net.ipv4.ip_forward = 1
SYSCTL
  sysctl --system >/dev/null
}

install_debian() {
  say "Installing containerd, kubelet and kubeadm $KUBERNETES_VERSION"
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q
  apt-get install -y -q ca-certificates curl gpg
  install -d -m 0755 /etc/apt/keyrings
  curl -fsSL "https://download.docker.com/linux/$DOCKER_REPO/gpg" | gpg --dearmor --yes -o /etc/apt/keyrings/cloister-docker.gpg
  curl -fsSL "https://pkgs.k8s.io/core:/stable:/v$KUBERNETES_MINOR/deb/Release.key" | gpg --dearmor --yes -o /etc/apt/keyrings/cloister-kubernetes.gpg
  chmod 0644 /etc/apt/keyrings/cloister-docker.gpg /etc/apt/keyrings/cloister-kubernetes.gpg
  echo "deb [signed-by=/etc/apt/keyrings/cloister-docker.gpg] https://download.docker.com/linux/$DOCKER_REPO $VERSION_CODENAME stable" \
    >/etc/apt/sources.list.d/cloister-docker.list
  echo "deb [signed-by=/etc/apt/keyrings/cloister-kubernetes.gpg] https://pkgs.k8s.io/core:/stable:/v$KUBERNETES_MINOR/deb/ /" \
    >/etc/apt/sources.list.d/cloister-kubernetes.list
  apt-get update -q
  apt-get install -y -q containerd.io "kubelet=$KUBERNETES_VERSION-*" "kubeadm=$KUBERNETES_VERSION-*"
  # An upgrade of the system must not move the node to another Kubernetes version.
  apt-mark hold kubelet kubeadm
}

install_redhat() {
  say "Installing containerd, kubelet and kubeadm $KUBERNETES_VERSION"
  curl -fsSL "https://download.docker.com/linux/$DOCKER_REPO/docker-ce.repo" -o /etc/yum.repos.d/cloister-docker.repo
  cat >/etc/yum.repos.d/cloister-kubernetes.repo <<REPO
[cloister-kubernetes]
name=Kubernetes v$KUBERNETES_MINOR
baseurl=https://pkgs.k8s.io/core:/stable:/v$KUBERNETES_MINOR/rpm/
enabled=1
gpgcheck=1
gpgkey=https://pkgs.k8s.io/core:/stable:/v$KUBERNETES_MINOR/rpm/repodata/repomd.xml.key
REPO
  dnf install -y containerd.io "kubelet-$KUBERNETES_VERSION" "kubeadm-$KUBERNETES_VERSION"
  # An upgrade of the system must not move the node to another Kubernetes version.
  echo 'exclude=kubelet kubeadm' >>/etc/yum.repos.d/cloister-kubernetes.repo
}

open_firewall() {
  command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1 || return 0
  say "Opening the firewall for the kubelet and the pod network (10250/tcp, 179/tcp, 5473/tcp, 4789/udp, 8472/udp)"
  firewall-cmd --quiet --permanent --add-port=10250/tcp --add-port=179/tcp --add-port=5473/tcp --add-port=4789/udp --add-port=8472/udp
  firewall-cmd --quiet --reload
}

configure_containerd() {
  say "Configuring containerd"
  install -d -m 0755 /etc/containerd
  containerd config default >/etc/containerd/config.toml
  sed -i 's/SystemdCgroup = false/SystemdCgroup = true/' /etc/containerd/config.toml
  grep -q 'SystemdCgroup = true' /etc/containerd/config.toml || fail "containerd's configuration has no SystemdCgroup setting"
  systemctl enable containerd
  systemctl restart containerd
}

join() {
  say "Joining $CLUSTER at $ENDPOINT"
  systemctl enable kubelet
  kubeadm join "$ENDPOINT" --token "$TOKEN" --discovery-token-ca-cert-hash "$CA_HASH"
  say "Done. This machine appears among the nodes of $CLUSTER in about a minute."
}

# In a function, so that a download that was cut runs nothing.
main() {
  check_machine
  disable_swap
  prepare_network
  "install_$FAMILY"
  open_firewall
  configure_containerd
  join
}

main "$@"
