#!/bin/bash
# Joins the hosted cluster with the commands of the node's bootstrap data. A try that failed half way leaves files
# that kubeadm refuses to overwrite, so the next one starts clean.
set -euo pipefail

if [ -e /var/lib/cloister/join-tried ]; then
  kubeadm reset --force --cri-socket unix:///var/run/crio/crio.sock || true
fi
touch /var/lib/cloister/join-tried
/bin/bash @SCRIPT@
touch @DONE@
# Both hold the join token.
rm -f @SCRIPT@ /run/kubeadm/kubeadm-join-config.yaml /var/lib/cloister/join-tried
