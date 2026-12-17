package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// IsolationLevel is what separates a node from this cluster.
// +kubebuilder:validation:Enum=Machine;VirtualMachine;SharedKernel;External
type IsolationLevel string

const (
	// IsolationMachine: the node is a physical machine of its own.
	IsolationMachine IsolationLevel = "Machine"
	// IsolationVM: the node has a kernel of its own, in a virtual machine.
	IsolationVM IsolationLevel = "VirtualMachine"
	// IsolationSharedKernel: the node shares this cluster's kernel, in a user namespace.
	IsolationSharedKernel IsolationLevel = "SharedKernel"
	// IsolationExternal: the node runs elsewhere (a cloud).
	IsolationExternal IsolationLevel = "External"
)

// ProviderType says who makes the machines.
// +kubebuilder:validation:Enum=BuiltIn;ClusterAPI
type ProviderType string

const (
	// ProviderBuiltIn is one of Cloister's drivers.
	ProviderBuiltIn ProviderType = "BuiltIn"
	// ProviderClusterAPI is a Cluster API infrastructure provider somebody installed (AWS, GCP, ...).
	ProviderClusterAPI ProviderType = "ClusterAPI"
)

// NodeProviderSpec teaches Cloister a place to run nodes. It is the plug-in point: an external provider is a
// Cluster API infrastructure provider plus one of these objects; no code in Cloister or its console.
type NodeProviderSpec struct {
	DisplayName string `json:"displayName"`
	// +optional
	Description string `json:"description,omitempty"`
	// Icon is an mdi icon name, or a data:image/svg+xml URI.
	// +optional
	Icon string `json:"icon,omitempty"`
	// +optional
	DocsURL string       `json:"docsURL,omitempty"`
	Type    ProviderType `json:"type"`
	// Driver of a BuiltIn provider: vm, pod or metal.
	// +kubebuilder:validation:Enum=vm;pod;metal
	// +optional
	Driver string `json:"driver,omitempty"`
	// Enabled offers the provider for new pools. Existing pools keep working.
	// +kubebuilder:default=true
	// +optional
	Enabled   *bool             `json:"enabled,omitempty"`
	Isolation ProviderIsolation `json:"isolation"`
	// Requirements are API kinds that must be served for the provider to work.
	// +optional
	Requirements []Requirement `json:"requirements,omitempty"`
	// ClusterTemplate makes the cluster-wide infrastructure object of a ClusterAPI provider (AWSCluster, ...).
	// +optional
	ClusterTemplate *TemplateSpec `json:"clusterTemplate,omitempty"`
	// MachineTemplate makes a pool's machine template (AWSMachineTemplate, ...).
	// +optional
	MachineTemplate *TemplateSpec `json:"machineTemplate,omitempty"`
	// ParametersSchema is the OpenAPI v3 schema of NodePool.spec.parameters. The console draws its form from
	// it: title, description, default, enum, minimum, maximum, pattern, and x-cloister-widget.
	// +kubebuilder:pruning:PreserveUnknownFields
	// +optional
	ParametersSchema *runtime.RawExtension `json:"parametersSchema,omitempty"`
	// PreJoinCommands every node of this provider runs, before the pool's own.
	// +optional
	PreJoinCommands []string `json:"preJoinCommands,omitempty"`
}

// ProviderIsolation says what separates this provider's nodes, for people.
type ProviderIsolation struct {
	Level IsolationLevel `json:"level"`
	// +optional
	Summary string `json:"summary,omitempty"`
}

// Requirement is an API kind a provider needs.
type Requirement struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	// Reason tells what it is for and how to get it.
	// +optional
	Reason string `json:"reason,omitempty"`
}

// TemplateSpec is an object whose strings are Go templates over .Cluster, .Pool, .Parameters and .Namespace.
// A string that is one whole {{ json ... }} action becomes the JSON value it prints.
type TemplateSpec struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	// +kubebuilder:pruning:PreserveUnknownFields
	Spec runtime.RawExtension `json:"spec"`
}

// NodeProviderStatus says whether the provider can be used.
type NodeProviderStatus struct {
	// +optional
	Ready bool `json:"ready"`
	// Missing requirements, as Kind.group.
	// +optional
	Missing []string `json:"missing,omitempty"`
	// Pools that use the provider.
	// +optional
	Pools int32 `json:"pools"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// NodeProvider is a place where hosted clusters can run nodes.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,categories=cloister
// +kubebuilder:printcolumn:name="Name",type=string,JSONPath=`.spec.displayName`
// +kubebuilder:printcolumn:name="Isolation",type=string,JSONPath=`.spec.isolation.level`
// +kubebuilder:printcolumn:name="Ready",type=boolean,JSONPath=`.status.ready`
type NodeProvider struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              NodeProviderSpec   `json:"spec"`
	Status            NodeProviderStatus `json:"status,omitempty"`
}

// NodeProviderList is a list of NodeProviders.
// +kubebuilder:object:root=true
type NodeProviderList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []NodeProvider `json:"items"`
}
