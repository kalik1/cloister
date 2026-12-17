#!/usr/bin/env bash
# engine.sh: builds charts/cloister-engine/files from the upstream releases it pins. Needs curl, helm, python3 (PyYAML).
#
# Cloister's engine is Cluster API (core and kubeadm bootstrap provider) and Kamaji, unchanged but for:
# - the variables clusterctl would fill, set here;
# - CRDs that stay when the chart is uninstalled: deleting them would delete every hosted cluster;
# - the CRDs' field descriptions left out: with them the Helm release is larger than a Secret may be (1 MiB);
# - Kamaji without its shared default etcd: each hosted cluster has its own.
set -euo pipefail
CAPI_VERSION=v1.14.5
CAPI_CORE_SHA256=e900439674f531a84823075d302f9ba75c895a1ed9f9a370068d9a6ac77ca69d
CAPI_BOOTSTRAP_SHA256=b236f99e8b9d29b6de07e0d36fb386bf13f500418456232a67f1d619026a4138
KAMAJI_VERSION=26.12.3-edge
KAMAJI_TARBALL_SHA256=07eac4d2176fd0bba00ca7565ed1516be68325f0d644fbbd80e0f1958f9baa18

out="$(cd "$(dirname "$0")/.." && pwd)/charts/cloister-engine/files"
tmp="$(mktemp -d "${TMPDIR:-/tmp}/engine.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT

fetch() { # url sha256 file
  curl -fsSL --retry 3 -o "$3" "$1"
  echo "$2  $3" | sha256sum -c --quiet
}
capi="https://github.com/kubernetes-sigs/cluster-api/releases/download/${CAPI_VERSION}"
fetch "$capi/core-components.yaml" "$CAPI_CORE_SHA256" "$tmp/core.yaml"
fetch "$capi/bootstrap-components.yaml" "$CAPI_BOOTSTRAP_SHA256" "$tmp/bootstrap.yaml"
fetch "https://github.com/clastix/kamaji/archive/refs/tags/${KAMAJI_VERSION}.tar.gz" "$KAMAJI_TARBALL_SHA256" "$tmp/kamaji.tgz"
mkdir "$tmp/kamaji"
tar xzf "$tmp/kamaji.tgz" -C "$tmp/kamaji" --strip-components=1
# The etcd subchart is turned off: its dependency entry would only make helm ask for it.
python3 - "$tmp/kamaji/charts/kamaji/Chart.yaml" "$KAMAJI_VERSION" <<'P'
import sys, yaml
p = sys.argv[1]; c = yaml.safe_load(open(p)); c.pop('dependencies', None); c.pop("annotations", None); c["appVersion"] = sys.argv[2]
yaml.safe_dump(c, open(p, 'w'))
P
rm -f "$tmp/kamaji/charts/kamaji/Chart.lock"
helm template kamaji "$tmp/kamaji/charts/kamaji" --namespace kamaji-system --include-crds \
  --set image.repository=docker.io/clastix/kamaji --set image.tag="$KAMAJI_VERSION" --set image.pullPolicy=IfNotPresent \
  --set kamaji-etcd.deploy=false --set defaultDatastoreName= \
  --set resources.limits.cpu=1 --set resources.limits.memory=512Mi --set resources.requests.memory=96Mi \
  > "$tmp/kamaji.yaml"

python3 - "$tmp" "$out" <<'P'
import re, sys, yaml
tmp, out = sys.argv[1:]
VARS = {"CLUSTER_TOPOLOGY": "false", "EXP_MACHINE_POOL": "false"}
def subst(text):
    return re.sub(r"\$\{([A-Z0-9_]+)(?::=([^}]*))?\}", lambda m: VARS.get(m.group(1), m.group(2) or ""), text)
class Dumper(yaml.CSafeDumper):
    pass
Dumper.ignore_aliases = lambda *a: True
def undescribed(schema):
    """The same schema without prose. Under "properties" the keys are field names: one may be called description."""
    if isinstance(schema, list):
        return [undescribed(x) for x in schema]
    if not isinstance(schema, dict):
        return schema
    return {k: ({n: undescribed(v) for n, v in x.items()} if k == "properties" else x if k in ("default", "enum", "example") else undescribed(x))
            for k, x in schema.items() if k != "description" or not isinstance(x, str)}
def write(src, crds, rest, namespace=None):
    docs = [d for d in yaml.load_all(subst(open(f"{tmp}/{src}").read()), Loader=yaml.CSafeLoader) if d]
    if namespace:
        docs.insert(0, {"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": namespace}})
    a, b = [], []
    for d in docs:
        d["metadata"].setdefault("labels", {})["app.kubernetes.io/part-of"] = "cloister-engine"
        if d["kind"] == "CustomResourceDefinition":
            d["metadata"].setdefault("annotations", {})["helm.sh/resource-policy"] = "keep"
            for v in d["spec"]["versions"]:
                v["schema"] = undescribed(v["schema"])
            a.append(d)
        else:
            b.append(d)
    # Sorted: helm 3 and 4 print the same objects in another order. Helm applies them by kind anyway.
    b.sort(key=lambda d: (d["kind"] != "Namespace", d["kind"], d["metadata"].get("namespace", ""), d["metadata"]["name"]))
    for name, part in ((crds, a), (rest, b)):
        with open(f"{out}/{name}", "w") as f:
            yaml.dump_all(part, f, Dumper=Dumper, explicit_start=True, width=4096, sort_keys=False)
write("core.yaml", "cluster-api-crds.yaml", "cluster-api.yaml")
write("bootstrap.yaml", "kubeadm-bootstrap-crds.yaml", "kubeadm-bootstrap.yaml")
write("kamaji.yaml", "kamaji-crds.yaml", "kamaji.yaml", "kamaji-system")
P
sed -i "s/^appVersion:.*/appVersion: \"cluster-api ${CAPI_VERSION}, kamaji ${KAMAJI_VERSION}\"/" "$out/../Chart.yaml"
