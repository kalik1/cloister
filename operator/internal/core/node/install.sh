#!/bin/bash
# Prepares a fresh Ubuntu or Debian for kubeadm: containerd, kubeadm, kubelet and kubectl of one version. An image that
# has them already is left as it is.
set -euo pipefail

version="${1:?usage: install.sh vX.Y.Z}"
plain="${version#v}"
minor="v${plain%.*}"

say() { echo "cloister: $*"; }

# retry: a new machine's network, and the package servers, are not always there at the first attempt.
retry() {
  local n
  for n in 1 2 3 4 5 6 7 8; do
    "$@" && return 0
    say "attempt $n failed: $*"
    sleep $((n * 5))
  done
  say "giving up: $*"
  return 1
}

kernel_settings() {
  printf 'overlay\nbr_netfilter\n' > /etc/modules-load.d/cloister.conf
  modprobe overlay
  modprobe br_netfilter
  cat > /etc/sysctl.d/90-cloister.conf <<'SYSCTL'
net.ipv4.ip_forward = 1
net.bridge.bridge-nf-call-iptables = 1
net.bridge.bridge-nf-call-ip6tables = 1
SYSCTL
  sysctl --quiet --system
  swapoff -a
  sed -i '/^[^#].*[[:space:]]swap[[:space:]]/s/^/#/' /etc/fstab
}

if ! command -v apt-get >/dev/null; then
  if command -v kubeadm >/dev/null && command -v kubelet >/dev/null; then
    say "no apt-get, but kubeadm and kubelet are there: using the image as it is"
    exit 0
  fi
  say "this image has neither apt-get nor kubeadm: use Ubuntu, Debian, or an image with kubeadm, kubelet and a container runtime"
  exit 1
fi

kernel_settings
export DEBIAN_FRONTEND=noninteractive
# Automatic upgrades hold the package lock at the first boot.
systemctl stop unattended-upgrades.service apt-daily.timer apt-daily-upgrade.timer 2>/dev/null || true
apt_get() { apt-get -o DPkg::Lock::Timeout=300 -o Acquire::Retries=3 -qq "$@"; }

if ! command -v kubeadm >/dev/null || [ "$(kubeadm version -o short)" != "$version" ]; then
  retry apt_get update
  retry apt_get install -y ca-certificates curl gpg
  install -d -m 0755 /etc/apt/keyrings
  retry curl -fsSL --max-time 60 -o /run/cloister-k8s.key "https://pkgs.k8s.io/core:/stable:/$minor/deb/Release.key"
  gpg --batch --yes --dearmor -o /etc/apt/keyrings/kubernetes.gpg /run/cloister-k8s.key
  chmod 0644 /etc/apt/keyrings/kubernetes.gpg
  echo "deb [signed-by=/etc/apt/keyrings/kubernetes.gpg] https://pkgs.k8s.io/core:/stable:/$minor/deb/ /" > /etc/apt/sources.list.d/kubernetes.list
  retry apt_get update
  retry apt_get install -y --allow-downgrades --allow-change-held-packages "kubelet=$plain-*" "kubeadm=$plain-*" "kubectl=$plain-*"
  apt-mark hold kubelet kubeadm kubectl >/dev/null
fi

if ! command -v containerd >/dev/null; then
  retry apt_get install -y containerd
fi
install -d -m 0755 /etc/containerd
containerd config default > /etc/containerd/config.toml
# The kubelet and containerd must agree on who manages the cgroups: systemd.
sed -i 's/SystemdCgroup = false/SystemdCgroup = true/' /etc/containerd/config.toml
systemctl enable --now containerd
systemctl restart containerd
systemctl enable kubelet
say "ready for kubeadm $version"
