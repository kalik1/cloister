// Package api is the gateway's API: the group version gateway.cloister.magesgate.com/v1alpha1.
//
// The group serves subresources only. Calls go to
//
//	/apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/{name}/{subresource}
//	/apis/gateway.cloister.magesgate.com/v1alpha1/bootmedia/{name}/download
//
// The parent objects are those of cloister.magesgate.com: discovery lists no parent resource here, so
// "kubectl get hostedclusters" always means the real ones.
package api

import (
	"slices"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/kalik1/cloister/operator/internal/metal/netboot"
)

const (
	// GroupName is the gateway's API group.
	GroupName = "gateway.cloister.magesgate.com"
	// Version is the only version of the group.
	Version = "v1alpha1"

	// ResourceClusters is the parent of the cluster subresources.
	ResourceClusters = "hostedclusters"
	// ResourceMedia is the parent of the download subresource.
	ResourceMedia = "bootmedia"

	// SubresourceProxy forwards to the hosted API server.
	SubresourceProxy = "proxy"
	// SubresourceKubeconfig issues a kubeconfig. Its role decides which of the next two rights it needs too.
	SubresourceKubeconfig = "kubeconfig"
	// SubresourceViewerKubeconfig exists in RBAC only: the right to a read-only kubeconfig.
	SubresourceViewerKubeconfig = "viewerkubeconfig"
	// SubresourceAdminKubeconfig exists in RBAC only: the right to an administrator kubeconfig.
	SubresourceAdminKubeconfig = "adminkubeconfig"
	// SubresourceJoinToken makes a token for a machine that is prepared by hand.
	SubresourceJoinToken = "jointoken"
	// SubresourceDownload signs a link to a BootMedia's ISO.
	SubresourceDownload = "download"
)

// GroupVersion is the group version of the gateway's API.
var GroupVersion = schema.GroupVersion{Group: GroupName, Version: Version}

// Role is what a kubeconfig, or a forwarded call, may do in the hosted cluster.
type Role string

const (
	// RoleViewer reads everything but Secrets.
	RoleViewer Role = "viewer"
	// RoleAdmin is cluster-admin of the hosted cluster.
	RoleAdmin Role = "admin"
)

// UserPrefix starts the name of every person the gateway lets into a hosted cluster. It keeps a user of this
// cluster from being taken for a user, or a service account, of the hosted one.
const UserPrefix = "cloister:"

// Group is the role's group in the hosted cluster (see package grants).
func (r Role) Group() string {
	if r == RoleAdmin {
		return "cloister:admins"
	}
	return "cloister:viewers"
}

// Lifetimes of what the gateway issues.
const (
	MinKubeconfigTTL     = 10 * time.Minute
	MaxKubeconfigTTL     = 30 * 24 * time.Hour
	DefaultKubeconfigTTL = time.Hour

	MinJoinTokenTTL     = 10 * time.Minute
	MaxJoinTokenTTL     = 24 * time.Hour
	DefaultJoinTokenTTL = time.Hour
)

// KubeconfigRequest is the body of POST hostedclusters/{name}/kubeconfig.
type KubeconfigRequest struct {
	// Role is viewer or admin. Empty: viewer.
	Role Role `json:"role,omitempty"`
	// TTLSeconds is how long the kubeconfig works. 0: an hour.
	TTLSeconds int64 `json:"ttlSeconds,omitempty"`
}

// KubeconfigResponse is its answer.
type KubeconfigResponse struct {
	Kubeconfig string      `json:"kubeconfig"`
	ExpiresAt  metav1.Time `json:"expiresAt"`
}

// JoinTokenRequest is the body of POST hostedclusters/{name}/jointoken.
type JoinTokenRequest struct {
	// TTLSeconds is how long new machines can join. 0: an hour.
	TTLSeconds int64 `json:"ttlSeconds,omitempty"`
}

// JoinTokenResponse is its answer.
type JoinTokenResponse struct {
	// Command joins a machine that has kubeadm, the kubelet and a container runtime.
	Command string `json:"command"`
	// Script prepares a new machine and joins it.
	Script    string      `json:"script"`
	ExpiresAt metav1.Time `json:"expiresAt"`
}

// DownloadResponse is the answer of POST bootmedia/{name}/download.
type DownloadResponse struct {
	ISOURL string `json:"isoURL"`
	// ExpiresAt is the end of ISOURL, 10 minutes or less from now.
	ExpiresAt metav1.Time `json:"expiresAt"`
	// IPXEURL goes into the network's DHCP or iPXE settings, so it works as long as the media does. It is left out
	// when the boot server has no plain HTTP port, which iPXE needs.
	IPXEURL string `json:"ipxeURL,omitempty"`
	// IPXEExpiresAt is the end of IPXEURL, and of the media.
	IPXEExpiresAt *metav1.Time `json:"ipxeExpiresAt,omitempty"`
	// Network is what to set in the network's DHCP and TFTP server. It ends with IPXEURL, and is left out with it.
	Network *NetworkStart `json:"network,omitempty"`
}

// NetworkStart has the values for a DHCP server that a person sets up: Cloister runs none.
type NetworkStart struct {
	// Folder is the address of the boot server's files for this media.
	Folder string `json:"folder"`
	// Rules are the answers of the DHCP server, for each kind of firmware.
	Rules []netboot.Rule `json:"rules"`
	// FetchFiles is the command that brings the files to the TFTP server.
	FetchFiles string `json:"fetchFiles"`
	// DnsmasqTFTP and DnsmasqHTTP are whole configurations of dnsmasq: with a TFTP server, and for UEFI HTTP Boot.
	DnsmasqTFTP string `json:"dnsmasqTFTP"`
	DnsmasqHTTP string `json:"dnsmasqHTTP"`
}

// Subresource is one thing the group serves.
type Subresource struct {
	Resource, Name, Kind string
	Verbs                []string
}

// Served is everything the group serves, in discovery's order.
var Served = []Subresource{
	{ResourceClusters, SubresourceProxy, "HostedClusterProxyOptions", []string{"get", "create", "update", "patch", "delete"}},
	{ResourceClusters, SubresourceKubeconfig, "KubeconfigRequest", []string{"create"}},
	{ResourceClusters, SubresourceJoinToken, "JoinTokenRequest", []string{"create"}},
	{ResourceMedia, SubresourceDownload, "DownloadRequest", []string{"create"}},
}

// Lookup finds what is served under a resource and a subresource name.
func Lookup(resource, name string) (Subresource, bool) {
	for _, s := range Served {
		if s.Resource == resource && s.Name == name {
			return s, true
		}
	}
	return Subresource{}, false
}

// Resources returns the group version's resources for discovery.
func Resources() []metav1.APIResource {
	out := make([]metav1.APIResource, 0, len(Served))
	for _, s := range Served {
		out = append(out, metav1.APIResource{Name: s.Resource + "/" + s.Name, Kind: s.Kind, Verbs: slices.Clone(s.Verbs)})
	}
	return out
}

// Group returns the group as discovery lists it.
func Group() metav1.APIGroup {
	gv := metav1.GroupVersionForDiscovery{GroupVersion: GroupVersion.String(), Version: Version}
	return metav1.APIGroup{Name: GroupName, Versions: []metav1.GroupVersionForDiscovery{gv}, PreferredVersion: gv}
}
