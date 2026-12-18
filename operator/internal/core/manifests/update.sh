#!/usr/bin/env bash
# Fetches the add-ons' own manifests and changes what Cloister needs otherwise. Run it after changing a version here,
# change addonVersions in ../addons.go too, and read the diff.
#
# << >> are filled in by renderManifest. Every change below is checked: a manifest that moved on stops the script.
set -euo pipefail
cd "$(dirname "$0")"

CALICO=v3.32.4
FLANNEL=v0.28.11
METRICS=v0.9.1
LOCAL_PATH=v0.0.39

fetch() { curl -sSfL -m 120 "$1"; }

# replace FILE FROM TO: FROM must be there.
replace() {
  python3 -I - "$@" <<'PY'
import sys
path, old, new = sys.argv[1], sys.argv[2], sys.argv[3]
text = open(path).read()
if old not in text:
    sys.exit(f"{path}: not found any more: {old!r}")
open(path, "w").write(text.replace(old, new))
PY
}

fetch "https://raw.githubusercontent.com/projectcalico/calico/$CALICO/manifests/calico.yaml" > calico.yaml
# VXLAN only: BGP and IP-in-IP between the nodes would need the consent of the network below.
replace calico.yaml 'calico_backend: "bird"' 'calico_backend: "vxlan"'
replace calico.yaml $'- name: CALICO_IPV4POOL_IPIP\n              value: "Always"' $'- name: CALICO_IPV4POOL_IPIP\n              value: "Never"'
replace calico.yaml $'- name: CALICO_IPV4POOL_VXLAN\n              value: "Never"' $'- name: CALICO_IPV4POOL_VXLAN\n              value: "Always"
            - name: CALICO_IPV4POOL_CIDR
              value: "<< .PodCIDR >>"
            # The network plugin below may drop what pods send to its own VXLAN port.
            - name: FELIX_VXLANPORT
              value: "<< .VXLANPort >>"'
replace calico.yaml $'\n                - -bird-live' ''
replace calico.yaml $'\n                - -bird-ready' ''

fetch "https://github.com/flannel-io/flannel/releases/download/$FLANNEL/kube-flannel.yml" > flannel.yaml
replace flannel.yaml '"Network": "10.244.0.0/16"' '"Network": "<< .PodCIDR >>"'
replace flannel.yaml '"Type": "vxlan"' '"Type": "vxlan",
        "Port": << .VXLANPort >>'

fetch "https://github.com/kubernetes-sigs/metrics-server/releases/download/$METRICS/components.yaml" > metrics-server.yaml
# The kubelets' certificates are signed by the cluster's CA: see ../csr.go.
replace metrics-server.yaml '- --metric-resolution=15s' '- --metric-resolution=15s
        - --kubelet-certificate-authority=/var/run/secrets/kubernetes.io/serviceaccount/ca.crt'

fetch "https://raw.githubusercontent.com/rancher/local-path-provisioner/$LOCAL_PATH/deploy/local-path-storage.yaml" > local-storage.yaml
replace local-storage.yaml $'kind: StorageClass\nmetadata:\n  name: local-path' $'kind: StorageClass\nmetadata:\n  name: local-path\n  annotations:\n    storageclass.kubernetes.io/is-default-class: "true"'
replace local-storage.yaml $'kind: Namespace\nmetadata:\n  name: local-path-storage' $'kind: Namespace\nmetadata:\n  name: local-path-storage\n  labels:\n    pod-security.kubernetes.io/enforce: privileged'
replace local-storage.yaml 'image: docker.io/library/busybox' 'image: docker.io/library/busybox:1.37.0'
# /var is the node's own disk in every kind of node. In a node that is a pod, /opt is the container's writable layer:
# what is there is lost when the pod starts again, and it is not counted in the node's disk.
replace local-storage.yaml '"paths":["/opt/local-path-provisioner"]' '"paths":["/var/lib/local-path-provisioner"]'
