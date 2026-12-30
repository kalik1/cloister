#!/usr/bin/env bash
# cluster-bundles.sh VERSION OUTDIR
#
# The files each GitHub Release carries next to the plugin:
#   cloister-engine.yaml   Cluster API and Kamaji (charts/cloister-engine)
#   cloister-cluster.yaml  Cloister: CRDs, controller, gateway, roles (charts/cloister)
#   cloister-boot.yaml     the boot server for physical machines, on top of cloister-cluster.yaml
#   cloister-boot-alone.yaml  the boot server without hosted clusters: all it needs, in place of the three above. What it
#                          has is also in cloister-cluster.yaml or cloister-boot.yaml, under the same names
#   cloister-<v>.tgz, cloister-engine-<v>.tgz   the same as Helm charts
# The plain files are for distributions (k4all) and for kubectl apply --server-side.
set -euo pipefail
version=${1:?version} out=${2:?output directory}
root=$(cd "$(dirname "$0")/../.." && pwd)
mkdir -p "$out"
for chart in cloister-engine cloister; do
  helm package "$root/charts/$chart" --version "$version" --app-version "$version" --destination "$out" >/dev/null
done
namespace='---
apiVersion: v1
kind: Namespace
metadata:
  name: cloister-system
  labels:
    pod-security.kubernetes.io/enforce: restricted
'
{
  echo "# The engine of Cloister ${version}: Cluster API and Kamaji (https://github.com/kalik1/cloister). Needs cert-manager."
  helm template cloister-engine "$out/cloister-engine-${version}.tgz" --namespace cloister-system --kube-version 1.36.0
} > "$out/cloister-engine.yaml"
{
  echo "# Cloister ${version} (https://github.com/kalik1/cloister). Apply cloister-engine.yaml first, both with --server-side."
  echo "$namespace"
  helm template cloister "$out/cloister-${version}.tgz" --namespace cloister-system --kube-version 1.36.0
} > "$out/cloister-cluster.yaml"
{
  echo "# The boot server of Cloister ${version}, for physical machines. Apply cloister-cluster.yaml first, then this with"
  echo "# --server-side. It asks for a volume of 5 GiB and opens the node ports 30443 and 30080."
  helm template cloister "$out/cloister-${version}.tgz" --namespace cloister-system --kube-version 1.36.0 --set boot.enabled=true |
    python3 "$(dirname "$0")/only-new.py" "$out/cloister-cluster.yaml"
} > "$out/cloister-boot.yaml"
{
  echo "# Cloister ${version} without hosted clusters (https://github.com/kalik1/cloister): the boot server and the list of"
  echo "# physical machines. Apply with --server-side. It needs no cloister-engine.yaml. It asks for a volume of 5 GiB and"
  echo "# opens the node ports 30443 and 30080."
  echo "$namespace"
  helm template cloister "$out/cloister-${version}.tgz" --namespace cloister-system --kube-version 1.36.0 --set hostedClusters.enabled=false
} > "$out/cloister-boot-alone.yaml"
for f in cloister-engine.yaml cloister-cluster.yaml cloister-boot.yaml cloister-boot-alone.yaml; do echo "$f: $(grep -c '^kind:' "$out/$f") objects"; done
