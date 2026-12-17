#!/usr/bin/env bash
# cluster-bundles.sh VERSION OUTDIR
#
# The files each GitHub Release carries next to the plugin:
#   cloister-engine.yaml   Cluster API and Kamaji (charts/cloister-engine)
#   cloister-cluster.yaml  Cloister: CRDs, controller, gateway, roles (charts/cloister)
#   cloister-<v>.tgz, cloister-engine-<v>.tgz   the same as Helm charts
# The plain files are for distributions (k4all) and for kubectl apply --server-side.
set -euo pipefail
version=${1:?version} out=${2:?output directory}
root=$(cd "$(dirname "$0")/../.." && pwd)
mkdir -p "$out"
for chart in cloister-engine cloister; do
  helm package "$root/charts/$chart" --version "$version" --destination "$out" >/dev/null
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
  helm template cloister "$out/cloister-${version}.tgz" --namespace cloister-system --kube-version 1.36.0 --set image.tag="$version"
} > "$out/cloister-cluster.yaml"
for f in cloister-engine.yaml cloister-cluster.yaml; do echo "$f: $(grep -c '^kind:' "$out/$f") objects"; done
