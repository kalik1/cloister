package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// NodePoolSpec is a group of equal nodes. NodePools live in their cluster's control-plane namespace.
// +kubebuilder:validation:XValidation:rule="self.clusterName == oldSelf.clusterName && self.provider == oldSelf.provider",message="a pool cannot move to another cluster or provider"
type NodePoolSpec struct {
	ClusterName string `json:"clusterName"`
	// Provider is a NodeProvider's name: vm, pod, metal, or an external one.
	Provider string `json:"provider"`
	// Replicas wanted. With Autoscaling set, the autoscaler writes it.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=500
	// +kubebuilder:default=1
	// +optional
	Replicas *int32 `json:"replicas,omitempty"`
	// +optional
	Autoscaling *AutoscalingSpec `json:"autoscaling,omitempty"`
	// KubernetesVersion of the kubelets. Empty: follows the control plane. Never newer than it, at most three minors older.
	// +kubebuilder:validation:Pattern=`^(v1\.[0-9]+\.[0-9]+)?$`
	// +optional
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`
	// Parameters are the provider's own settings, checked against its NodeProvider's parametersSchema.
	// +kubebuilder:pruning:PreserveUnknownFields
	// +optional
	Parameters *runtime.RawExtension `json:"parameters,omitempty"`
	// Labels the nodes register with.
	// +optional
	Labels map[string]string `json:"labels,omitempty"`
	// Taints the nodes register with.
	// +optional
	Taints []corev1.Taint `json:"taints,omitempty"`
	// +kubebuilder:default={}
	// +optional
	Rollout RolloutSpec `json:"rollout,omitempty"`
	// +kubebuilder:default={}
	// +optional
	HealthCheck HealthCheckSpec `json:"healthCheck,omitempty"`
	// SSHAuthorizedKeys of the node's administrator account. Empty: nobody signs in to the nodes.
	// +optional
	SSHAuthorizedKeys []string `json:"sshAuthorizedKeys,omitempty"`
	// PreJoinCommands run on each node, as root, before it joins.
	// +optional
	PreJoinCommands []string `json:"preJoinCommands,omitempty"`
	// PostJoinCommands run after the join.
	// +optional
	PostJoinCommands []string `json:"postJoinCommands,omitempty"`
	// +optional
	Paused bool `json:"paused,omitempty"`
}

// AutoscalingSpec bounds the cluster autoscaler.
// +kubebuilder:validation:XValidation:rule="self.min <= self.max",message="min is at most max"
type AutoscalingSpec struct {
	// +kubebuilder:validation:Minimum=0
	Min int32 `json:"min"`
	// +kubebuilder:validation:Minimum=1
	Max int32 `json:"max"`
}

// RolloutSpec is how nodes are replaced when the pool changes.
type RolloutSpec struct {
	// +kubebuilder:default=1
	// +optional
	MaxSurge *intstr.IntOrString `json:"maxSurge,omitempty"`
	// +kubebuilder:default=0
	// +optional
	MaxUnavailable *intstr.IntOrString `json:"maxUnavailable,omitempty"`
	// DrainTimeoutSeconds gives up on draining a node after this long. 0: never.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:default=600
	// +optional
	DrainTimeoutSeconds *int32 `json:"drainTimeoutSeconds,omitempty"`
}

// HealthCheckSpec replaces nodes that stop answering.
type HealthCheckSpec struct {
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
	// +kubebuilder:validation:Minimum=60
	// +kubebuilder:default=300
	// +optional
	UnhealthyAfterSeconds int32 `json:"unhealthyAfterSeconds,omitempty"`
	// +kubebuilder:validation:Minimum=60
	// +kubebuilder:default=1200
	// +optional
	StartupTimeoutSeconds int32 `json:"startupTimeoutSeconds,omitempty"`
	// MaxUnhealthy: above it nothing is replaced, since the cause is likely not the nodes.
	// +kubebuilder:default="40%"
	// +optional
	MaxUnhealthy *intstr.IntOrString `json:"maxUnhealthy,omitempty"`
}

// PoolPhase is the pool's state in one word.
// +kubebuilder:validation:Enum=Pending;Scaling;Updating;Ready;Degraded;Paused;Blocked;Deleting
type PoolPhase string

const (
	PoolPending  PoolPhase = "Pending"
	PoolScaling  PoolPhase = "Scaling"
	PoolUpdating PoolPhase = "Updating"
	PoolReady    PoolPhase = "Ready"
	PoolDegraded PoolPhase = "Degraded"
	PoolPaused   PoolPhase = "Paused"
	// PoolBlocked needs a person: a refused provider, invalid parameters, no free host.
	PoolBlocked  PoolPhase = "Blocked"
	PoolDeleting PoolPhase = "Deleting"
)

// NodePoolStatus is what Cloister sees.
type NodePoolStatus struct {
	// +optional
	Phase PoolPhase `json:"phase,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Replicas that exist; the scale subresource reads it.
	// +optional
	Replicas int32 `json:"replicas"`
	// +optional
	ReadyReplicas int32 `json:"readyReplicas"`
	// +optional
	UpToDateReplicas int32 `json:"upToDateReplicas"`
	// Selector of the pool's Machines, for the scale subresource.
	// +optional
	Selector string `json:"selector,omitempty"`
	// Version of the newest nodes.
	// +optional
	Version string `json:"version,omitempty"`
	// Machines of the pool.
	// +listType=map
	// +listMapKey=name
	// +optional
	Machines []MachineStatus `json:"machines,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// MachineStatus is one node of the pool, from its creation to its end.
type MachineStatus struct {
	Name string `json:"name"`
	// Phase is Cluster API's: Pending, Provisioning, Provisioned, Running, Deleting, Failed.
	// +optional
	Phase string `json:"phase,omitempty"`
	// +optional
	NodeName string `json:"nodeName,omitempty"`
	// +optional
	Ready bool `json:"ready"`
	// +optional
	Version string `json:"version,omitempty"`
	// +optional
	Addresses []string `json:"addresses,omitempty"`
	// Workload is what runs it here: VirtualMachine/<ns>/<name>, Pod/<ns>/<name>, Host/<ns>/<name>.
	// +optional
	Workload string `json:"workload,omitempty"`
	// +optional
	UpToDate bool `json:"upToDate"`
	// +optional
	CreatedAt *metav1.Time `json:"createdAt,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
}

// NodePool is a group of equal nodes of a hosted cluster.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:subresource:scale:specpath=.spec.replicas,statuspath=.status.replicas,selectorpath=.status.selector
// +kubebuilder:resource:shortName=npool,categories=cloister
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.spec.clusterName`
// +kubebuilder:printcolumn:name="Provider",type=string,JSONPath=`.spec.provider`
// +kubebuilder:printcolumn:name="Wanted",type=integer,JSONPath=`.spec.replicas`
// +kubebuilder:printcolumn:name="Ready",type=integer,JSONPath=`.status.readyReplicas`
// +kubebuilder:printcolumn:name="Version",type=string,JSONPath=`.status.version`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
type NodePool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              NodePoolSpec   `json:"spec"`
	Status            NodePoolStatus `json:"status,omitempty"`
}

// NodePoolList is a list of NodePools.
// +kubebuilder:object:root=true
type NodePoolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []NodePool `json:"items"`
}
