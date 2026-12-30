// Package v1alpha1 is k4all.cloister.magesgate.com/v1alpha1: machines for the k4all cluster that Cloister runs on.
//
// It is a group of its own because of who may write it. Cloister's administrators have every verb on the whole group
// cloister.magesgate.com. A NodeApproval gives a machine the join data of the cluster that Cloister itself runs on, so
// no role of Cloister can make one: k4all's operator does it, for a request of an administrator of that cluster.
// +kubebuilder:object:generate=true
// +groupName=k4all.cloister.magesgate.com
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// GroupVersion is the API group and version of every kind in this package.
var GroupVersion = schema.GroupVersion{Group: "k4all.cloister.magesgate.com", Version: "v1alpha1"}

// SchemeBuilder registers the kinds of this package.
var SchemeBuilder = runtime.NewSchemeBuilder(addKnownTypes)

// AddToScheme adds the kinds of this package to a scheme.
var AddToScheme = SchemeBuilder.AddToScheme

func addKnownTypes(s *runtime.Scheme) error {
	s.AddKnownTypes(GroupVersion, &NodeApproval{}, &NodeApprovalList{})
	metav1.AddToGroupVersion(s, GroupVersion)
	return nil
}

const (
	// KickstartKey is the key of the kickstart in the Secret spec.kickstartSecretName.
	KickstartKey = "kickstart"
	// ConditionInstallerReady is True when the boot server holds the files of the installer. Cloister writes it.
	ConditionInstallerReady = "InstallerReady"
	// ConditionNodeReady is True when the node is Ready, with its name in the message. k4all's operator writes it.
	ConditionNodeReady = "NodeReady"
)

// NodeApprovalSpec approves one waiting machine as a node of the k4all cluster that Cloister runs on.
type NodeApprovalSpec struct {
	// HostName is the Host in cloister-system.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	HostName string `json:"hostName"`
	// Start is the Host's status.start as the person who approves saw it. It names one start of the machine: when the
	// machine started again since, somebody has to look at it again.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	Start string `json:"start"`
	// Disk to ERASE and install on. The kickstart names the same path.
	Disk ApprovedDisk `json:"disk"`
	// Installer names the release of k4all to install.
	Installer InstallerSource `json:"installer"`
	// KernelArguments of the installer beside Cloister's own, for a network without DHCP: ip=, nameserver=, vlan=.
	// Every program on the machine can read them.
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:Pattern=`^(ip|nameserver|vlan|ifname|bond|rd\.route)=[!-~]{1,250}$`
	// +optional
	KernelArguments []string `json:"kernelArguments,omitempty"`
	// KickstartSecretName is a Secret of cloister-system with the finished kickstart under the key kickstart.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	KickstartSecretName string `json:"kickstartSecretName"`
	// ExpiresAt is the last moment to begin: after it the machine gets nothing, starts no installer, and no installer
	// begins to write. An installation that has begun goes on.
	ExpiresAt metav1.Time `json:"expiresAt"`
	// AllowNetworkStart accepts a machine that did not start from a media that somebody downloaded and wrote: one that
	// started over the network, or through its baseboard controller (Host.status.startedFrom). Cloister cannot tell
	// whether somebody on the way changed what such a machine runs, and it gets the join data of this cluster.
	// +optional
	AllowNetworkStart bool `json:"allowNetworkStart,omitempty"`
}

// ApprovedDisk names one disk so that no other can be taken for it.
type ApprovedDisk struct {
	// Path is a name that lasts, of the disk's byID or aliases in the Host's inventory. When another disk of the machine
	// has the same serial number and size, only a name under /dev/disk/by-path counts. No comma and no #: a kickstart
	// takes them for the end of the name.
	// +kubebuilder:validation:Pattern=`^/dev/disk/by-(id|path)/[a-zA-Z0-9][a-zA-Z0-9+=@_.:-]{0,250}$`
	Path string `json:"path"`
	// Serial of the disk in the inventory. Empty only when the inventory has none.
	// +kubebuilder:validation:MaxLength=128
	// +optional
	Serial string `json:"serial,omitempty"`
	// Bytes is the size of the disk in the inventory.
	// +kubebuilder:validation:Minimum=1
	Bytes int64 `json:"bytes"`
}

// InstallerSource is the list of the installer's files that a release of k4all publishes.
type InstallerSource struct {
	// Release of k4all, as v2.8.6.
	// +kubebuilder:validation:Pattern=`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`
	// +kubebuilder:validation:MaxLength=64
	Release string `json:"release"`
	// ListURL is the address of the release's installer-files.json. The files are beside it.
	// +kubebuilder:validation:Pattern=`^https://[!-~]+$`
	// +kubebuilder:validation:MaxLength=1024
	ListURL string `json:"listURL"`
	// ListSHA256 is the checksum of that list, which holds the checksums of the files.
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{64}$`
	ListSHA256 string `json:"listSHA256"`
}

// NodeApprovalPhase is how far a machine is.
// +kubebuilder:validation:Enum=Refused;Accepted;Installing;Installed;Failed
type NodeApprovalPhase string

const (
	// ApprovalRefused: the machine cannot have it now. Nothing was given to it, and Cloister looks again until the end.
	ApprovalRefused NodeApprovalPhase = "Refused"
	// ApprovalAccepted: the machine is kept for this node, and its disk is untouched.
	ApprovalAccepted NodeApprovalPhase = "Accepted"
	// ApprovalInstalling: the machine has its data. The approval cannot be changed or taken back.
	ApprovalInstalling NodeApprovalPhase = "Installing"
	// ApprovalInstalled: the disk is written. The node is awaited.
	ApprovalInstalled NodeApprovalPhase = "Installed"
	// ApprovalFailed is final.
	ApprovalFailed NodeApprovalPhase = "Failed"
)

// Ended tells whether nothing more happens under an approval.
func (p NodeApprovalPhase) Ended() bool { return p == ApprovalInstalled || p == ApprovalFailed }

// NodeApprovalStatus is what became of the approval. Cloister writes it, but for the condition NodeReady.
type NodeApprovalStatus struct {
	// +optional
	Phase NodeApprovalPhase `json:"phase,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
	// Progress of the installation, 0 to 100.
	// +optional
	Progress int32 `json:"progress,omitempty"`
	// FetchedAt is when the machine got the kickstart. From then on the spec is fixed.
	// +optional
	FetchedAt *metav1.Time `json:"fetchedAt,omitempty"`
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// NodeApproval approves one waiting machine as a node of the k4all cluster that Cloister runs on. Only k4all's operator
// makes them.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=nodeapprovals
// +kubebuilder:printcolumn:name="Host",type=string,JSONPath=`.spec.hostName`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Release",type=string,JSONPath=`.spec.installer.release`
// +kubebuilder:printcolumn:name="Expires",type=string,JSONPath=`.spec.expiresAt`
// +kubebuilder:validation:XValidation:rule="self.spec == oldSelf.spec || !has(oldSelf.status) || !has(oldSelf.status.fetchedAt)",message="the machine has its join data already: the approval cannot be changed any more"
type NodeApproval struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              NodeApprovalSpec   `json:"spec"`
	Status            NodeApprovalStatus `json:"status,omitempty"`
}

// NodeApprovalList is a list of NodeApprovals.
// +kubebuilder:object:root=true
type NodeApprovalList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []NodeApproval `json:"items"`
}
