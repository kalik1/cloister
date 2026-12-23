package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// HostedClusterSpec is the wanted state of a hosted cluster.
type HostedClusterSpec struct {
	// DisplayName is the name people read.
	// +kubebuilder:validation:MaxLength=80
	// +optional
	DisplayName string `json:"displayName,omitempty"`
	// +kubebuilder:validation:MaxLength=500
	// +optional
	Description string `json:"description,omitempty"`
	// KubernetesVersion of the control plane, as vX.Y.Z. It moves up one minor at a time and never down.
	// +kubebuilder:validation:Pattern=`^v1\.[0-9]+\.[0-9]+$`
	KubernetesVersion string `json:"kubernetesVersion"`
	// +kubebuilder:default={}
	// +optional
	ControlPlane ControlPlaneSpec `json:"controlPlane,omitempty"`
	// +kubebuilder:default={}
	// +optional
	Etcd EtcdSpec `json:"etcd,omitempty"`
	// +kubebuilder:default={}
	// +optional
	Endpoint EndpointSpec `json:"endpoint,omitempty"`
	// The CEL rule of NetworkingSpec reads these fields, so the default spells them out.
	// +kubebuilder:default={podCIDR:"10.244.0.0/16",serviceCIDR:"10.112.0.0/16",dnsDomain:"cluster.local",cni:Calico}
	// +optional
	Networking NetworkingSpec `json:"networking,omitempty"`
	// +kubebuilder:default={}
	// +optional
	Isolation IsolationSpec `json:"isolation,omitempty"`
	// +kubebuilder:default={}
	// +optional
	Addons AddonsSpec `json:"addons,omitempty"`
	// Access gives people of this (management) cluster rights on this hosted cluster only.
	// +optional
	Access AccessSpec `json:"access,omitempty"`
	// InfrastructureProvider is the NodeProvider that owns the cluster-wide infrastructure. Empty: Cloister's
	// own, which runs vm, pod and metal pools side by side. An external one (a Cluster API infrastructure
	// provider) must be the provider of every pool of the cluster.
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="the infrastructure provider cannot change"
	// +optional
	InfrastructureProvider string `json:"infrastructureProvider,omitempty"`
	// Paused stops every change to this cluster. What runs keeps running.
	// +optional
	Paused bool `json:"paused,omitempty"`
	// DeletionProtection refuses the deletion of the HostedCluster until it is turned off.
	// +optional
	DeletionProtection bool `json:"deletionProtection,omitempty"`
}

// ControlPlaneSpec sizes the API server, controller manager and scheduler.
type ControlPlaneSpec struct {
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=5
	// +kubebuilder:default=1
	// +optional
	Replicas int32 `json:"replicas,omitempty"`
	// +optional
	APIServer ComponentSpec `json:"apiServer,omitempty"`
	// +optional
	ControllerManager ComponentSpec `json:"controllerManager,omitempty"`
	// +optional
	Scheduler ComponentSpec `json:"scheduler,omitempty"`
	// ExtraCertSANs are more names or addresses the API server's certificate is valid for.
	// +optional
	ExtraCertSANs []string `json:"extraCertSANs,omitempty"`
	// OIDC lets people sign in to the hosted cluster with an identity provider.
	// +optional
	OIDC *OIDCSpec `json:"oidc,omitempty"`
	// +optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	// +optional
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`
}

// ComponentSpec is one control-plane component.
type ComponentSpec struct {
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`
	// ExtraArgs are more command line flags, as --name=value.
	// +optional
	ExtraArgs []string `json:"extraArgs,omitempty"`
}

// OIDCSpec is the API server's OpenID Connect sign-in.
type OIDCSpec struct {
	// +kubebuilder:validation:Pattern=`^https://`
	IssuerURL string `json:"issuerURL"`
	ClientID  string `json:"clientID"`
	// +kubebuilder:default=email
	// +optional
	UsernameClaim string `json:"usernameClaim,omitempty"`
	// +optional
	UsernamePrefix string `json:"usernamePrefix,omitempty"`
	// +kubebuilder:default=groups
	// +optional
	GroupsClaim string `json:"groupsClaim,omitempty"`
	// +optional
	GroupsPrefix string `json:"groupsPrefix,omitempty"`
}

// EtcdSpec is the cluster's own etcd. It is never shared with another cluster.
type EtcdSpec struct {
	// +kubebuilder:validation:Enum=1;3;5
	// +kubebuilder:default=1
	// +optional
	Replicas int32 `json:"replicas,omitempty"`
	// StorageClassName of the members' volumes. Empty: CloisterConfig's, else the cluster's default class.
	// +optional
	StorageClassName string `json:"storageClassName,omitempty"`
	// +kubebuilder:default="4Gi"
	// +optional
	Size resource.Quantity `json:"size,omitempty"`
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`
	// +optional
	Snapshots SnapshotSpec `json:"snapshots,omitempty"`
}

// SnapshotSpec keeps etcd snapshots on a volume of the control-plane namespace.
type SnapshotSpec struct {
	// +optional
	Enabled bool `json:"enabled,omitempty"`
	// +kubebuilder:default="0 */6 * * *"
	// +optional
	Schedule string `json:"schedule,omitempty"`
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	// +kubebuilder:default=8
	// +optional
	Keep int32 `json:"keep,omitempty"`
	// +optional
	StorageClassName string `json:"storageClassName,omitempty"`
	// +kubebuilder:default="5Gi"
	// +optional
	Size resource.Quantity `json:"size,omitempty"`
}

// EndpointType is how the hosted API server is reached.
// +kubebuilder:validation:Enum=NodePort;LoadBalancer;Passthrough
type EndpointType string

const (
	// EndpointNodePort uses a port of the management nodes.
	EndpointNodePort EndpointType = "NodePort"
	// EndpointLoadBalancer uses a Service of type LoadBalancer (MetalLB, kube-vip, a cloud).
	EndpointLoadBalancer EndpointType = "LoadBalancer"
	// EndpointPassthrough shares Traefik's port 443 by name (SNI); TLS ends in the hosted API server.
	EndpointPassthrough EndpointType = "Passthrough"
)

// EndpointSpec is where the hosted API server answers.
type EndpointSpec struct {
	// +kubebuilder:default=NodePort
	// +optional
	Type EndpointType `json:"type,omitempty"`
	// Hostname of a Passthrough endpoint. Empty: api.<cluster>.<ingress domain>.
	// +optional
	Hostname string `json:"hostname,omitempty"`
	// Address is the IP nodes and people use. NodePort: empty means a management node's. LoadBalancer: empty
	// means the one the load balancer gives.
	// +optional
	Address string `json:"address,omitempty"`
	// Port, for NodePort. 0: Cloister picks a free one.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=65535
	// +optional
	Port int32 `json:"port,omitempty"`
	// +optional
	LoadBalancerClass string `json:"loadBalancerClass,omitempty"`
	// AllowedCIDRs, for LoadBalancer: the sources that may reach the API. Empty: any.
	// +optional
	AllowedCIDRs []string `json:"allowedCIDRs,omitempty"`
}

// CNIType is the pod network of the hosted cluster.
// +kubebuilder:validation:Enum=Calico;Flannel;None
type CNIType string

const (
	CNICalico  CNIType = "Calico"
	CNIFlannel CNIType = "Flannel"
	// CNINone leaves the network to the user: nodes stay NotReady until one is installed.
	CNINone CNIType = "None"
)

// NetworkingSpec is the hosted cluster's network.
// +kubebuilder:validation:XValidation:rule="self.podCIDR == oldSelf.podCIDR && self.serviceCIDR == oldSelf.serviceCIDR && self.dnsDomain == oldSelf.dnsDomain",message="the cluster networks cannot change"
type NetworkingSpec struct {
	// +kubebuilder:default="10.244.0.0/16"
	// +optional
	PodCIDR string `json:"podCIDR,omitempty"`
	// +kubebuilder:default="10.112.0.0/16"
	// +optional
	ServiceCIDR string `json:"serviceCIDR,omitempty"`
	// +kubebuilder:default="cluster.local"
	// +optional
	DNSDomain string `json:"dnsDomain,omitempty"`
	// +kubebuilder:default=Calico
	// +optional
	CNI CNIType `json:"cni,omitempty"`
}

// IsolationSpec separates the hosted cluster from this one and from the other hosted clusters.
type IsolationSpec struct {
	// NetworkPolicies: nodes reach their own API server, DNS and the internet; nothing else of this cluster.
	// +kubebuilder:default=true
	// +optional
	NetworkPolicies *bool `json:"networkPolicies,omitempty"`
	// BlockedCIDRs are more networks the nodes may not reach (the LAN, storage). The management cluster's
	// own pod, service and node addresses are always blocked.
	// +optional
	BlockedCIDRs []string `json:"blockedCIDRs,omitempty"`
	// AllowedCIDRs are exceptions to BlockedCIDRs.
	// +optional
	AllowedCIDRs []string `json:"allowedCIDRs,omitempty"`
	// AllowSharedKernel accepts pools whose nodes share this cluster's kernel (the pod provider).
	// +optional
	AllowSharedKernel bool `json:"allowSharedKernel,omitempty"`
	// AllowedNetworks are the additional networks (NetworkAttachmentDefinitions, "namespace/name") that node VMs may
	// be attached to. NetworkPolicies do not bind such a network, so whoever may make pools cannot choose one freely:
	// a pool with another network is refused.
	// +optional
	// +listType=set
	AllowedNetworks []string `json:"allowedNetworks,omitempty"`
	// AllowedRuntimeClasses are the RuntimeClasses of this cluster that node pods may name. A RuntimeClass can loosen
	// what holds a pod, and bring it onto hosts that are reserved: a pool with another one is refused.
	// +optional
	// +listType=set
	AllowedRuntimeClasses []string `json:"allowedRuntimeClasses,omitempty"`
	// Quota caps what the cluster's nodes may take here, whatever its pools ask for.
	// +optional
	Quota QuotaSpec `json:"quota,omitempty"`
}

// QuotaSpec is a ResourceQuota of the nodes namespace. A field left out is not capped.
type QuotaSpec struct {
	// +optional
	CPU *resource.Quantity `json:"cpu,omitempty"`
	// +optional
	Memory *resource.Quantity `json:"memory,omitempty"`
	// +optional
	Storage *resource.Quantity `json:"storage,omitempty"`
	// +optional
	Nodes *int32 `json:"nodes,omitempty"`
}

// AddonsSpec are what Cloister installs inside the hosted cluster.
type AddonsSpec struct {
	// +kubebuilder:default=true
	// +optional
	MetricsServer *bool `json:"metricsServer,omitempty"`
	// LoadBalancer publishes the hosted cluster's LoadBalancer Services through this cluster, on the nodes that are pods or virtual machines.
	// +optional
	LoadBalancer bool `json:"loadBalancer,omitempty"`
	// MaxLoadBalancers is how many Services are published at most: their addresses come from a pool that all share.
	// +kubebuilder:default=10
	// +kubebuilder:validation:Minimum=0
	// +optional
	MaxLoadBalancers *int32 `json:"maxLoadBalancers,omitempty"`
	// LocalStorage installs a StorageClass on the nodes' own disks.
	// +optional
	LocalStorage bool `json:"localStorage,omitempty"`
	// Manifests are more YAML documents to keep applied in the hosted cluster.
	// +optional
	Manifests []ManifestRef `json:"manifests,omitempty"`
}

// ManifestRef is a ConfigMap of the control-plane namespace whose every key is YAML for the hosted cluster.
type ManifestRef struct {
	ConfigMapName string `json:"configMapName"`
}

// AccessSpec binds roles of the management cluster in the hosted cluster's namespaces.
type AccessSpec struct {
	// Admins manage pools and get administrator kubeconfigs of the hosted cluster.
	// +optional
	Admins []rbacv1.Subject `json:"admins,omitempty"`
	// Viewers see the cluster and get read-only kubeconfigs.
	// +optional
	Viewers []rbacv1.Subject `json:"viewers,omitempty"`
	// ListInHeadlamp puts the cluster in Headlamp's own list of clusters, next to this one: every page Headlamp has
	// for a cluster then works on it. Headlamp gets no credential: it reaches the cluster through the gateway, and
	// each person signs in to it as to this cluster, with the rights they have here.
	// +optional
	ListInHeadlamp bool `json:"listInHeadlamp,omitempty"`
}

// ClusterPhase is the cluster's state in one word.
// +kubebuilder:validation:Enum=Pending;Provisioning;Ready;Upgrading;Restoring;Degraded;Paused;Deleting;Failed
type ClusterPhase string

const (
	ClusterPending      ClusterPhase = "Pending"
	ClusterProvisioning ClusterPhase = "Provisioning"
	ClusterReady        ClusterPhase = "Ready"
	ClusterUpgrading    ClusterPhase = "Upgrading"
	ClusterRestoring    ClusterPhase = "Restoring"
	ClusterDegraded     ClusterPhase = "Degraded"
	ClusterPaused       ClusterPhase = "Paused"
	ClusterDeleting     ClusterPhase = "Deleting"
	ClusterFailed       ClusterPhase = "Failed"
)

// HostedClusterStatus is what Cloister sees.
type HostedClusterStatus struct {
	// +optional
	Phase ClusterPhase `json:"phase,omitempty"`
	// Message explains the phase in one sentence.
	// +optional
	Message string `json:"message,omitempty"`
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Version the control plane runs now.
	// +optional
	Version string `json:"version,omitempty"`
	// VersionHistory, newest first, at most 10.
	// +optional
	VersionHistory []VersionRecord `json:"versionHistory,omitempty"`
	// +optional
	ControlPlaneNamespace string `json:"controlPlaneNamespace,omitempty"`
	// +optional
	NodesNamespace string `json:"nodesNamespace,omitempty"`
	// Endpoint as https://host:port.
	// +optional
	Endpoint string `json:"endpoint,omitempty"`
	// +optional
	ControlPlane ReplicaStatus `json:"controlPlane,omitempty"`
	// +optional
	Etcd EtcdStatus `json:"etcd,omitempty"`
	// Nodes over every pool.
	// +optional
	Nodes ReplicaStatus `json:"nodes,omitempty"`
	// +optional
	Pools int32 `json:"pools,omitempty"`
	// What the nodes of the hosted cluster offer to pods: the sum of their allocatable.
	// +optional
	Capacity corev1.ResourceList `json:"capacity,omitempty"`
	// Isolation is the weakest level among the pools.
	// +optional
	Isolation IsolationLevel `json:"isolation,omitempty"`
	// Addons and their state.
	// +listType=map
	// +listMapKey=name
	// +optional
	Addons []AddonStatus `json:"addons,omitempty"`
	// Certificates of the control plane and etcd: when they end, never what they hold.
	// +listType=map
	// +listMapKey=name
	// +optional
	Certificates []CertificateStatus `json:"certificates,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// VersionRecord is a version the control plane reached.
type VersionRecord struct {
	Version string `json:"version"`
	// +optional
	StartedAt *metav1.Time `json:"startedAt,omitempty"`
	// +optional
	CompletedAt *metav1.Time `json:"completedAt,omitempty"`
}

// ReplicaStatus counts wanted and ready replicas.
type ReplicaStatus struct {
	// +optional
	Desired int32 `json:"desired"`
	// +optional
	Ready int32 `json:"ready"`
}

// EtcdStatus is the datastore's health.
type EtcdStatus struct {
	ReplicaStatus `json:",inline"`
	// +optional
	LastSnapshot *SnapshotRecord `json:"lastSnapshot,omitempty"`
	// Snapshots are the files that can be restored, the newest first.
	// +optional
	// +listType=map
	// +listMapKey=name
	Snapshots []SnapshotFile `json:"snapshots,omitempty"`
	// Restore is the last restore of a snapshot, or the one that runs.
	// +optional
	Restore *RestoreRecord `json:"restore,omitempty"`
	// RestoredRevision is the revision etcd had after the last restore whose members agreed. The next restore starts
	// above it: clients must never see a revision that is lower than one they saw before.
	// +optional
	RestoredRevision int64 `json:"restoredRevision,omitempty"`
}

// SnapshotFile is an etcd snapshot on the cluster's snapshot volume.
type SnapshotFile struct {
	Name string `json:"name"`
	// +optional
	Time metav1.Time `json:"time,omitempty"`
	// +optional
	SizeBytes int64 `json:"sizeBytes,omitempty"`
}

// RestoreRecord is one restore of an etcd snapshot. Its step is kept here because the cluster is down between
// Stopping and Starting: a controller that restarts must go on from there.
type RestoreRecord struct {
	Snapshot  string      `json:"snapshot"`
	StartedAt metav1.Time `json:"startedAt"`
	// +optional
	CompletedAt *metav1.Time `json:"completedAt,omitempty"`
	// +kubebuilder:validation:Enum=Running;Succeeded;Failed
	Result string `json:"result"`
	// Step is where the restore is, and where it ended when it failed: after Stopping, the cluster stays stopped
	// until another restore succeeds. It is empty only after a success.
	// +optional
	// +kubebuilder:validation:Enum=Saving;Checking;Stopping;Writing;Starting
	Step string `json:"step,omitempty"`
	// WithoutSaving is true when the state before the restore was not saved.
	// +optional
	WithoutSaving bool `json:"withoutSaving,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
}

// SnapshotRecord is the last etcd snapshot run.
type SnapshotRecord struct {
	// +optional
	Time metav1.Time `json:"time,omitempty"`
	// +kubebuilder:validation:Enum=Succeeded;Failed;Running
	Result string `json:"result"`
	// +optional
	Message string `json:"message,omitempty"`
}

// AddonStatus is one thing Cloister runs inside the hosted cluster.
type AddonStatus struct {
	Name string `json:"name"`
	// +optional
	Version string `json:"version,omitempty"`
	Ready   bool   `json:"ready"`
	// +optional
	Message string `json:"message,omitempty"`
}

// CertificateStatus is the lifetime of one certificate.
type CertificateStatus struct {
	// Name, as cluster-ca, etcd-ca, etcd-server, apiserver, front-proxy-client.
	Name     string      `json:"name"`
	NotAfter metav1.Time `json:"notAfter"`
	// RenewsAt is when it is renewed on its own. Absent: nobody renews it.
	// +optional
	RenewsAt *metav1.Time `json:"renewsAt,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
}

// HostedCluster is a Kubernetes cluster whose control plane runs as pods of this cluster.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=hc,categories=cloister
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 40",message="the name is at most 40 characters"
// +kubebuilder:validation:XValidation:rule="!(self.metadata.name in ['system']) && !self.metadata.name.endsWith('-nodes')",message="this name is reserved"
// +kubebuilder:printcolumn:name="Version",type=string,JSONPath=`.status.version`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Nodes",type=integer,JSONPath=`.status.nodes.ready`
// +kubebuilder:printcolumn:name="Endpoint",type=string,JSONPath=`.status.endpoint`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type HostedCluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              HostedClusterSpec   `json:"spec"`
	Status            HostedClusterStatus `json:"status,omitempty"`
}

// HostedClusterList is a list of HostedClusters.
// +kubebuilder:object:root=true
type HostedClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HostedCluster `json:"items"`
}
