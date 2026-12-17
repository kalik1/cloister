// Package v1alpha1 is Cloister's Cluster API infrastructure and control-plane provider (contract v1beta2).
// People do not write these objects: HostedCluster and NodePool make them.
// +kubebuilder:object:generate=true
// +groupName=infrastructure.cloister.magesgate.com
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// GroupVersion is the API group and version of every kind in this package.
var GroupVersion = schema.GroupVersion{Group: "infrastructure.cloister.magesgate.com", Version: "v1alpha1"}

// SchemeBuilder registers the kinds of this package.
var SchemeBuilder = runtime.NewSchemeBuilder(func(s *runtime.Scheme) error {
	s.AddKnownTypes(GroupVersion,
		&CloisterCluster{}, &CloisterClusterList{},
		&CloisterControlPlane{}, &CloisterControlPlaneList{},
		&CloisterMachineTemplate{}, &CloisterMachineTemplateList{},
		&CloisterMachine{}, &CloisterMachineList{},
	)
	metav1.AddToGroupVersion(s, GroupVersion)
	return nil
})

// AddToScheme adds the kinds of this package to a scheme.
var AddToScheme = SchemeBuilder.AddToScheme

// APIEndpoint is the hosted API server's address.
type APIEndpoint struct {
	Host string `json:"host"`
	Port int32  `json:"port"`
}

// Initialization is the contract's "provisioned" report.
type Initialization struct {
	// +optional
	Provisioned *bool `json:"provisioned,omitempty"`
	// +optional
	ControlPlaneInitialized *bool `json:"controlPlaneInitialized,omitempty"`
}

// CloisterClusterSpec is the cluster-wide infrastructure.
type CloisterClusterSpec struct {
	// +optional
	ControlPlaneEndpoint *APIEndpoint `json:"controlPlaneEndpoint,omitempty"`
}

// CloisterClusterStatus reports to Cluster API.
type CloisterClusterStatus struct {
	// +optional
	Initialization Initialization `json:"initialization,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// CloisterCluster is the InfraCluster of Cloister's own providers.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
type CloisterCluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              CloisterClusterSpec   `json:"spec,omitempty"`
	Status            CloisterClusterStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type CloisterClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []CloisterCluster `json:"items"`
}

// CloisterControlPlaneSpec mirrors the HostedCluster for Cluster API.
type CloisterControlPlaneSpec struct {
	// +optional
	Version string `json:"version,omitempty"`
	// +optional
	Replicas *int32 `json:"replicas,omitempty"`
	// +optional
	ControlPlaneEndpoint *APIEndpoint `json:"controlPlaneEndpoint,omitempty"`
}

// CloisterControlPlaneStatus reports the Kamaji control plane to Cluster API.
type CloisterControlPlaneStatus struct {
	// +optional
	Initialization Initialization `json:"initialization,omitempty"`
	// +optional
	ExternalManagedControlPlane *bool `json:"externalManagedControlPlane,omitempty"`
	// +optional
	Version string `json:"version,omitempty"`
	// +optional
	Replicas *int32 `json:"replicas,omitempty"`
	// +optional
	ReadyReplicas *int32 `json:"readyReplicas,omitempty"`
	// +optional
	AvailableReplicas *int32 `json:"availableReplicas,omitempty"`
	// +optional
	UpToDateReplicas *int32 `json:"upToDateReplicas,omitempty"`
	// +optional
	Selector string `json:"selector,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// CloisterControlPlane is the control-plane object Cluster API watches.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
type CloisterControlPlane struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              CloisterControlPlaneSpec   `json:"spec,omitempty"`
	Status            CloisterControlPlaneStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type CloisterControlPlaneList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []CloisterControlPlane `json:"items"`
}

// CloisterMachineSpec is one node.
type CloisterMachineSpec struct {
	// ProviderID is cloister://<driver>/<cluster>/<machine>.
	// +optional
	ProviderID string `json:"providerID,omitempty"`
	// Driver is vm, pod or metal.
	// +kubebuilder:validation:Enum=vm;pod;metal
	Driver string `json:"driver"`
	// Parameters are the pool's, already checked.
	// +kubebuilder:pruning:PreserveUnknownFields
	// +optional
	Parameters runtime.RawExtension `json:"parameters,omitempty"`
}

// MachineAddress is an address of the node.
type MachineAddress struct {
	// +kubebuilder:validation:Enum=Hostname;ExternalIP;InternalIP;ExternalDNS;InternalDNS
	Type    string `json:"type"`
	Address string `json:"address"`
}

// CloisterMachineStatus reports to Cluster API.
type CloisterMachineStatus struct {
	// +optional
	Initialization Initialization `json:"initialization,omitempty"`
	// +optional
	Addresses []MachineAddress `json:"addresses,omitempty"`
	// Workload is VirtualMachine/<ns>/<name>, Pod/<ns>/<name> or Host/<ns>/<name>.
	// +optional
	Workload string `json:"workload,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// CloisterMachine is the InfraMachine of one node.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
type CloisterMachine struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              CloisterMachineSpec   `json:"spec"`
	Status            CloisterMachineStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type CloisterMachineList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []CloisterMachine `json:"items"`
}

// CloisterMachineTemplateSpec wraps the machine's spec.
type CloisterMachineTemplateSpec struct {
	Template CloisterMachineTemplateResource `json:"template"`
}

// CloisterMachineTemplateResource is the template.
type CloisterMachineTemplateResource struct {
	Spec CloisterMachineSpec `json:"spec"`
}

// CloisterMachineTemplate is immutable: a changed pool makes a new one.
// +kubebuilder:object:root=true
// +kubebuilder:metadata:labels="cluster.x-k8s.io/v1beta2=v1alpha1"
type CloisterMachineTemplate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a machine template cannot change"
	Spec CloisterMachineTemplateSpec `json:"spec"`
}

// +kubebuilder:object:root=true
type CloisterMachineTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []CloisterMachineTemplate `json:"items"`
}
