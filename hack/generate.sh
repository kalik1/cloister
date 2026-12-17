#!/usr/bin/env bash
# generate.sh: deep copies and CRDs from operator/api. CI fails when they are not committed.
set -euo pipefail
cd "$(dirname "$0")/../operator"
gen="${CONTROLLER_GEN:-go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.23.0}"
$gen object paths=./api/...
$gen crd paths=./api/... output:crd:dir=../charts/cloister/files/crds
