#!/bin/bash
# Fetches the Cloister agent from the boot server. Only a server with a certificate of the boot media's CA is
# believed, for the program and for its checksum. The program is not on the media, so a media made before an
# update of Cloister still gets an agent that fits the server.
set -euo pipefail

case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64) arch=arm64 ;;
  *) echo "Cloister has no agent for $(uname -m)." >&2; exit 1 ;;
esac

url='@URL@' ca='@CA@' agent='@AGENT@'

get() { curl --fail --silent --show-error --location --proto '=https' --cacert "$ca" --connect-timeout 15 --retry 5 --retry-all-errors --output "$2" "$1"; }

new="$(mktemp -p /run cloister-agent.XXXXXX)"
trap 'rm -f "$new" "$new.sha256"' EXIT
get "$url$arch.sha256" "$new.sha256"
want="$(cut -d ' ' -f 1 "$new.sha256")"
if [ -x "$agent" ] && [ "$(sha256sum "$agent" | cut -d ' ' -f 1)" = "$want" ]; then
  exit 0
fi
echo "Fetching the Cloister agent from the boot server."
get "$url$arch" "$new"
if [ "$(sha256sum "$new" | cut -d ' ' -f 1)" != "$want" ]; then
  echo "The agent arrived damaged. Trying again." >&2
  exit 1
fi
install -m 0755 "$new" "$agent"
restorecon "$agent" 2>/dev/null || true
