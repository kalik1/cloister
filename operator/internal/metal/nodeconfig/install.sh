#!/bin/bash
# Installs the container runtime, kubelet and kubeadm of one Kubernetes version on Fedora CoreOS.
#
# They are layered with rpm-ostree from the projects' own signed repositories: rpm-ostree checks the signatures,
# gives the files their SELinux labels (the node stays enforcing) and switches to the new system in one step, at a
# restart. So this runs twice: it installs and restarts, then it prepares what the packages left to do.
#
# The repositories' signing keys are downloaded here and kept only when their fingerprints are the pinned ones. The
# repository file names the kept files, so rpm-ostree never takes a key from a server by itself.
set -euo pipefail

packages=(@PACKAGES@)
done_file=/var/lib/cloister/installed

# pinned_key FILE FINGERPRINT...: tells whether FILE holds package signing keys with these fingerprints and no other
# key. HTTPS only says which server sent the file. The fingerprint says that it is the key the project publishes, so
# a package server or a certificate in the wrong hands cannot make this machine trust somebody else's packages.
pinned_key() {
  local file="$1" home found fingerprint
  shift
  home="$(mktemp -d)"
  found="$(gpg --homedir "$home" --batch --quiet --with-colons --import-options show-only --import "$file" 2>/dev/null |
    awk -F: '$1 == "pub" { primary = 1 } $1 == "fpr" && primary { print $10; primary = 0 }')" || true
  rm -rf "$home"
  [ -n "$found" ] || return 1
  for fingerprint in $found; do
    case " $* " in
      *" $fingerprint "*) ;;
      *) return 1 ;;
    esac
  done
}

# fetch_key URL FILE FINGERPRINT...: downloads a signing key and keeps it as FILE only when it is a pinned one.
fetch_key() {
  local url="$1" file="$2"
  shift 2
  curl -fsSL --retry 5 --max-time 60 -o "$file.new" "$url"
  if ! pinned_key "$file.new" "$@"; then
    rm -f "$file.new"
    echo "The signing key from $url is not the one its project publishes: nothing is installed." >&2
    echo "If the project announced a new key, update Cloister. If not, somebody may be changing this machine's downloads." >&2
    exit 1
  fi
  mv -f "$file.new" "$file"
  chmod 0644 "$file"
}

if ! rpm -q "${packages[@]}" >/dev/null 2>&1; then
  echo "Installing ${packages[*]}. The machine restarts after it."
  install -d -m 0755 @KEY_DIR@
@KEYS@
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
