"""only-new.py BASE < manifests: prints the objects that BASE does not have, and those it has with other content."""
import sys

import yaml


def objects(stream):
    return {
        (d["apiVersion"], d["kind"], d["metadata"].get("namespace"), d["metadata"]["name"]): d
        for d in yaml.safe_load_all(stream)
        if d
    }


with open(sys.argv[1], encoding="utf-8") as f:
    base = objects(f)
new = [d for k, d in objects(sys.stdin).items() if base.get(k) != d]
if not new:
    sys.exit("only-new.py: nothing is new")
print("---\n" + yaml.safe_dump_all(new, sort_keys=False, width=1000), end="")
