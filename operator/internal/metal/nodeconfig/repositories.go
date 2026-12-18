package nodeconfig

import (
	"fmt"
	"strings"
)

// keyDir is where the node keeps the signing keys it checked.
const keyDir = "/etc/pki/rpm-gpg"

// repository is one place the node's packages come from, for one minor version of Kubernetes (%s in the addresses).
type repository struct {
	id, name string
	baseURL  string
	keyURL   string
	// fingerprints of the keys that may sign its packages. HTTPS alone would trust whoever holds the server or one
	// of the world's certificate authorities; with these, the node takes only the key the project itself publishes.
	// A key whose end date is extended keeps its fingerprint. A new key needs its fingerprint added here, next to
	// the old one while both are in use: until then nodes of that repository do not install, on purpose.
	fingerprints []string
}

// The repositories of the Kubernetes project and of CRI-O. Their packages are signed, and so is the list of them.
//
// The fingerprints were compared in 2026-12 with the pages of the build service that makes the packages, which is
// not the server the node downloads from:
// https://build.opensuse.org/projects/isv:kubernetes/signing_keys and
// https://build.opensuse.org/projects/isv:cri-o/signing_keys.
var repositories = []repository{{
	id: "kubernetes", name: "Kubernetes",
	baseURL:      "https://pkgs.k8s.io/core:/stable:/v%s/rpm/",
	keyURL:       "https://pkgs.k8s.io/core:/stable:/v%s/rpm/repodata/repomd.xml.key",
	fingerprints: []string{"DE15B14486CD377B9E876E1A234654DA9A296436"},
}, {
	id: "cri-o", name: "CRI-O",
	baseURL:      "https://download.opensuse.org/repositories/isv:/cri-o:/stable:/v%s/rpm/",
	keyURL:       "https://download.opensuse.org/repositories/isv:/cri-o:/stable:/v%s/rpm/repodata/repomd.xml.key",
	fingerprints: []string{"85B67D5C50100B1AC8CEFE49CBA9C85640A2B579"},
}}

func (r repository) keyFile() string { return keyDir + "/cloister-" + r.id + ".asc" }

// repositoryFile names the repositories for rpm-ostree, with the key files the install script checked and kept:
// a key is never taken from a server at the moment it is needed.
func repositoryFile(minor string) string {
	var b strings.Builder
	for _, r := range repositories {
		fmt.Fprintf(&b, "[%s]\nname=%s v%s\nbaseurl=%s\nenabled=1\ngpgcheck=1\ngpgkey=file://%s\n\n",
			r.id, r.name, minor, fmt.Sprintf(r.baseURL, minor), r.keyFile())
	}
	return b.String()
}

// fetchKeys is the part of the install script that downloads and checks every repository's key.
func fetchKeys(minor string) string {
	var lines []string
	for _, r := range repositories {
		lines = append(lines, fmt.Sprintf("  fetch_key '%s' '%s' %s", fmt.Sprintf(r.keyURL, minor), r.keyFile(), strings.Join(r.fingerprints, " ")))
	}
	return strings.Join(lines, "\n")
}
