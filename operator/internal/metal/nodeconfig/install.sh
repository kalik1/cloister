#!/bin/bash
# Installs the container runtime, kubelet and kubeadm of one Kubernetes version on Fedora CoreOS.
#
# They are layered with rpm-ostree from the projects' own signed repositories: rpm-ostree checks the GPG keys,
# gives the files their SELinux labels (the node stays enforcing) and switches to the new system in one step, at a
# restart. So this runs twice: it installs and restarts, then it prepares what the packages left to do.
set -euo pipefail

packages=(@PACKAGES@)
done_file=/var/lib/cloister/installed

if ! rpm -q "${packages[@]}" >/dev/null 2>&1; then
  echo "Installing ${packages[*]}. The machine restarts after it."
  # A try that was cut short can leave a transaction, or a new system that was not started yet.
  rpm-ostree cancel >/dev/null 2>&1 || true
  rpm-ostree install --idempotent --allow-inactive --assumeyes "${packages[@]}"
  systemctl reboot
  # Nothing may start on the old system while it goes down.
  sleep infinity
fi

# Packages put /opt/cni in the read-only part of the system, and network plug-ins install themselves into it.
if [ -L /var/opt/cni ]; then
  rm -f /var/opt/cni
fi
mkdir -p /var/opt/cni/bin
if [ -d /usr/lib/opt/cni/bin ]; then
  cp -a --update=none /usr/lib/opt/cni/bin/. /var/opt/cni/bin/
fi
restorecon -RF /var/opt/cni || true

# CRI-O's own bridge would give addresses to the first pods before the cluster's network plug-in arrives.
rm -f /etc/cni/net.d/*crio*.conf /etc/cni/net.d/*crio*.conflist

systemctl daemon-reload
systemctl enable --now crio.service
systemctl enable kubelet.service
touch "$done_file"
echo "Kubernetes is installed."
