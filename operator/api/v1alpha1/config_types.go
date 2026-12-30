package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CloisterConfigSpec are the installation's settings. One object, named cloister.
type CloisterConfigSpec struct {
	// +optional
	Defaults DefaultsSpec `json:"defaults,omitempty"`
	// ManagementCIDRs are more networks of this cluster no hosted node may reach. Pod, Service and node
	// addresses are found without it; add what Cloister cannot see (a second network, storage).
	// +optional
	ManagementCIDRs []string `json:"managementCIDRs,omitempty"`
	// NodeAddress is the address hosted API servers are reached at with NodePort, an IP address or a name. Empty: a
	// control-plane node's.
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^([A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?|[0-9A-Fa-f:.]+)?$`
	// +optional
	NodeAddress string `json:"nodeAddress,omitempty"`
	// IngressDomain for Passthrough endpoints. Empty on k4all: k4all's ingress domain.
	// +optional
	IngressDomain string `json:"ingressDomain,omitempty"`
	// +optional
	Metal MetalConfig `json:"metal,omitempty"`
}

// DefaultsSpec fill what a new cluster leaves empty.
type DefaultsSpec struct {
	// +optional
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`
	// +optional
	StorageClassName string `json:"storageClassName,omitempty"`
	// +optional
	Endpoint EndpointType `json:"endpoint,omitempty"`
	// +optional
	SSHAuthorizedKeys []string `json:"sshAuthorizedKeys,omitempty"`
}

// MetalConfig is the bare-metal service.
type MetalConfig struct {
	// Enabled runs the boot server. It keeps Fedora CoreOS images (about 1 GB each) on its volume.
	// +optional
	Enabled bool `json:"enabled,omitempty"`
	// ExternalURL machines reach the boot server at, as https://192.0.2.1:30443: a name or an IP address, and a port.
	// Empty: the node address and the Service's node port. It stands in scripts that run as root on the machines.
	// +kubebuilder:validation:MaxLength=270
	// +kubebuilder:validation:Pattern=`^(https://([A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?/?)?$`
	// +optional
	ExternalURL string `json:"externalURL,omitempty"`
	// MediaLifetimeHours of a BootMedia without expiresAt.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=168
	// +optional
	MediaLifetimeHours int32 `json:"mediaLifetimeHours,omitempty"`
	// Stream of Fedora CoreOS.
	// +kubebuilder:validation:Enum=stable;testing;next
	// +kubebuilder:default=stable
	// +optional
	Stream string `json:"stream,omitempty"`
}

// CloisterConfigStatus is what Cloister found in this cluster.
type CloisterConfigStatus struct {
	// Version of Cloister.
	// +optional
	Version string `json:"version,omitempty"`
	// Engine components: cluster-api, kubeadm-bootstrap, kamaji, cert-manager.
	// +listType=map
	// +listMapKey=name
	// +optional
	Engine []AddonStatus `json:"engine,omitempty"`
	// KubernetesVersions offered for new clusters and upgrades, newest first.
	// +optional
	KubernetesVersions []string `json:"kubernetesVersions,omitempty"`
	// +optional
	Platform PlatformStatus `json:"platform,omitempty"`
	// BootURL is the boot server's address, when it runs.
	// +optional
	BootURL string `json:"bootURL,omitempty"`
	// Headlamp is the list of hosted clusters that Cloister keeps for Headlamp. Absent: Cloister was installed
	// without the namespace of Headlamp, and keeps none.
	// +optional
	Headlamp *HeadlampStatus `json:"headlamp,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// HeadlampStatus is the list of the hosted clusters with spec.access.listInHeadlamp: a kubeconfig without
// credentials, which Headlamp reads from a ConfigMap of its own namespace.
type HeadlampStatus struct {
	// Namespace Headlamp runs in, as Cloister was told at its installation.
	Namespace string `json:"namespace"`
	// ConfigMap of that namespace that holds the list, under the key "config".
	ConfigMap string `json:"configMap"`
	// ClusterName is the name Headlamp gives this cluster. A hosted cluster of that name cannot be listed.
	ClusterName string `json:"clusterName"`
	// Clusters in the list now.
	// +listType=set
	// +optional
	Clusters []string `json:"clusters,omitempty"`
}

// PlatformStatus is what the management cluster offers.
type PlatformStatus struct {
	// +optional
	K4all bool `json:"k4all"`
	// +optional
	K4allVersion string `json:"k4allVersion,omitempty"`
	// +optional
	KubeVirt bool `json:"kubeVirt"`
	// +optional
	LoadBalancer string `json:"loadBalancer,omitempty"`
	// +optional
	Traefik bool `json:"traefik"`
	// NetworkPolicyEngine that enforces policies (Calico, Cilium, ...). Empty: none was found, so network
	// isolation cannot be promised.
	// +optional
	NetworkPolicyEngine string `json:"networkPolicyEngine,omitempty"`
	// UserNamespaces: the nodes can run pods in user namespaces.
	// +optional
	UserNamespaces bool `json:"userNamespaces"`
	// +optional
	IngressDomain string `json:"ingressDomain,omitempty"`
	// +optional
	NodeAddress string `json:"nodeAddress,omitempty"`
	// +optional
	DefaultStorageClass string `json:"defaultStorageClass,omitempty"`
	// ManagementCIDRs that hosted nodes are kept from.
	// +optional
	ManagementCIDRs []string `json:"managementCIDRs,omitempty"`
}

// CloisterConfig is the installation's settings and what it found.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,categories=cloister
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'cloister'",message="the one CloisterConfig is named cloister"
type CloisterConfig struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              CloisterConfigSpec   `json:"spec,omitempty"`
	Status            CloisterConfigStatus `json:"status,omitempty"`
}

// CloisterConfigList is a list of CloisterConfigs.
// +kubebuilder:object:root=true
type CloisterConfigList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []CloisterConfig `json:"items"`
}
