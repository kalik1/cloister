package v1alpha1

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// HostSpec is what people decide about a physical machine. Hosts live in cloister-system; a machine makes
// its own Host when it boots a BootMedia.
type HostSpec struct {
	// Approved lets the host be installed. A host that enrolled itself waits for a person, unless its
	// BootMedia approves hosts on its own.
	// +optional
	Approved bool `json:"approved,omitempty"`
	// Hostname the installed node takes. Empty: the Host's name.
	// +kubebuilder:validation:MaxLength=63
	// +optional
	Hostname string `json:"hostname,omitempty"`
	// InstallDisk is the disk to ERASE and install on, as /dev/disk/by-id/... or a name of status.inventory.
	// Empty: the smallest empty disk of 20 GB or more that is not removable. A disk with data is only taken when it is the machine's only one.
	// +optional
	InstallDisk string `json:"installDisk,omitempty"`
	// ReservedFor keeps the host for one hosted cluster.
	// +optional
	ReservedFor string `json:"reservedFor,omitempty"`
	// +optional
	Network *HostNetwork `json:"network,omitempty"`
	// BMC turns the machine on and off and boots it from the network or from the boot ISO.
	// +optional
	BMC *BMCSpec `json:"bmc,omitempty"`
	// Maintenance keeps the host out of new pools.
	// +optional
	Maintenance bool `json:"maintenance,omitempty"`
	// WipeOnRelease erases the disk's signatures when the host leaves its pool.
	// +kubebuilder:default=true
	// +optional
	WipeOnRelease *bool `json:"wipeOnRelease,omitempty"`
}

// HostNetwork is a static address. Without it the host uses DHCP.
type HostNetwork struct {
	// Interface name or MAC address. Empty on a Host: the card the machine reached Cloister with (the uplink in
	// its inventory), or any card when Cloister does not know it. Empty on a BootMedia: any card.
	// +optional
	Interface string `json:"interface,omitempty"`
	// Address with its prefix, as 192.0.2.10/24.
	Address string `json:"address"`
	// +optional
	Gateway string `json:"gateway,omitempty"`
	// +optional
	DNS []string `json:"dns,omitempty"`
	// +optional
	VLAN int32 `json:"vlan,omitempty"`
}

// BMCSpec is a Redfish baseboard controller.
type BMCSpec struct {
	// Address, as https://bmc.example/redfish/v1/Systems/1.
	// +kubebuilder:validation:Pattern=`^https?://`
	Address string `json:"address"`
	// CredentialsSecretName is a Secret of cloister-system with the keys username and password.
	CredentialsSecretName string `json:"credentialsSecretName"`
	// +optional
	InsecureSkipVerify bool `json:"insecureSkipVerify,omitempty"`
}

// HostPhase is the machine's state in one word.
// +kubebuilder:validation:Enum=Discovered;Available;Claimed;Installing;Rebooting;Joined;Releasing;Maintenance;Offline;Failed
type HostPhase string

const (
	// HostDiscovered waits for approval.
	HostDiscovered HostPhase = "Discovered"
	// HostAvailable can be claimed by a pool.
	HostAvailable  HostPhase = "Available"
	HostClaimed    HostPhase = "Claimed"
	HostInstalling HostPhase = "Installing"
	HostRebooting  HostPhase = "Rebooting"
	HostJoined     HostPhase = "Joined"
	// HostReleasing must boot the Cloister media again to be wiped and come back.
	HostReleasing   HostPhase = "Releasing"
	HostMaintenance HostPhase = "Maintenance"
	HostOffline     HostPhase = "Offline"
	HostFailed      HostPhase = "Failed"
)

// HostStatus is what the machine's agent reports, and who uses it.
type HostStatus struct {
	// +optional
	Phase HostPhase `json:"phase,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
	// Progress of the installation, 0 to 100.
	// +optional
	Progress int32 `json:"progress,omitempty"`
	// LastSeen is the agent's last report.
	// +optional
	LastSeen *metav1.Time `json:"lastSeen,omitempty"`
	// BootMedia it enrolled with.
	// +optional
	BootMedia string `json:"bootMedia,omitempty"`
	// ClaimedBy is the CloisterMachine that uses the host.
	// +optional
	ClaimedBy *HostClaim `json:"claimedBy,omitempty"`
	// K4all is set while the machine belongs to the k4all cluster that Cloister runs on, from the moment a NodeApproval
	// (k4all.cloister.magesgate.com) is accepted. No pool gets the host then.
	// +optional
	K4all *K4allClaim `json:"k4all,omitempty"`
	// Start names the machine's present start from a boot media. Every start has another one.
	// +optional
	Start string `json:"start,omitempty"`
	// StartedFrom is how that start came about, as the machine's token proves it: Media (an ISO that somebody
	// downloaded), Network, or Baseboard (an ISO that Cloister gave to the baseboard controller).
	// +optional
	StartedFrom HostStartedFrom `json:"startedFrom,omitempty"`
	// +optional
	Inventory *HostInventory `json:"inventory,omitempty"`
	// +optional
	PoweredOn *bool `json:"poweredOn,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// HostStartedFrom is how a machine came to its live system.
// +kubebuilder:validation:Enum=Media;Network;Baseboard
type HostStartedFrom string

const (
	// StartedFromMedia: from an ISO that somebody downloaded over HTTPS and wrote.
	StartedFromMedia HostStartedFrom = "Media"
	// StartedFromNetwork: its first files came over plain HTTP, and anybody on the way could change them.
	StartedFromNetwork HostStartedFrom = "Network"
	// StartedFromBaseboard: its baseboard controller fetched the ISO. Such a controller does not know Cloister's CA, so
	// Cloister cannot tell whether the ISO arrived as it was sent.
	StartedFromBaseboard HostStartedFrom = "Baseboard"
)

// HostClaim points to the machine that uses a host.
type HostClaim struct {
	Cluster   string `json:"cluster"`
	Pool      string `json:"pool"`
	Namespace string `json:"namespace"`
	Machine   string `json:"machine"`
}

// K4allStep is how far a machine is on its way into the k4all cluster.
// +kubebuilder:validation:Enum=Accepted;Fetched;Starting;Installing;Installed;Joined;Failed
type K4allStep string

const (
	// K4allAccepted: nothing was given to the machine yet, and its disk is untouched.
	K4allAccepted K4allStep = "Accepted"
	// K4allFetched: the machine has the kickstart with the join data. Its disk is untouched.
	K4allFetched K4allStep = "Fetched"
	// K4allStarting: the live system was told to start the installer, which has not said a word yet.
	K4allStarting K4allStep = "Starting"
	// K4allInstalling: the installer runs and may have erased the disk.
	K4allInstalling K4allStep = "Installing"
	// K4allInstalled: the disk is written, and the node is awaited.
	K4allInstalled K4allStep = "Installed"
	K4allJoined    K4allStep = "Joined"
	K4allFailed    K4allStep = "Failed"
)

// K4allClaim is the approval that has the host.
type K4allClaim struct {
	// Approval is the name of the NodeApproval in cloister-system.
	Approval    string    `json:"approval"`
	ApprovalUID types.UID `json:"approvalUID"`
	Release     string    `json:"release"`
	Step        K4allStep `json:"step"`
	// +optional
	Message string `json:"message,omitempty"`
	// Since is when the step began.
	Since metav1.Time `json:"since"`
	// NodeName is the Node of this cluster that the machine runs, once it joined.
	// +optional
	NodeName string `json:"nodeName,omitempty"`
}

// HostInventory is the hardware.
type HostInventory struct {
	// +optional
	Manufacturer string `json:"manufacturer,omitempty"`
	// +optional
	Product string `json:"product,omitempty"`
	// +optional
	SerialNumber string `json:"serialNumber,omitempty"`
	// +optional
	SystemUUID string `json:"systemUUID,omitempty"`
	// +kubebuilder:validation:Enum=amd64;arm64
	// +optional
	Architecture string `json:"architecture,omitempty"`
	// +optional
	CPUModel string `json:"cpuModel,omitempty"`
	// +optional
	CPUs int32 `json:"cpus,omitempty"`
	// +optional
	Memory resource.Quantity `json:"memory,omitempty"`
	// Firmware is UEFI or BIOS.
	// +optional
	Firmware string `json:"firmware,omitempty"`
	// +optional
	Virtual bool `json:"virtual,omitempty"`
	// +optional
	Disks []HostDisk `json:"disks,omitempty"`
	// +optional
	NICs []HostNIC `json:"nics,omitempty"`
	// +optional
	GPUs []string `json:"gpus,omitempty"`
}

// HostDisk is a disk.
type HostDisk struct {
	Name string `json:"name"`
	// +optional
	ByID string `json:"byID,omitempty"`
	// Aliases are the other names of the same disk under /dev/disk/by-id and /dev/disk/by-path. installDisk may
	// be any of them.
	// +optional
	Aliases []string `json:"aliases,omitempty"`
	// Serial number of the disk. Empty when it has none, as many disks of virtual machines.
	// +optional
	Serial string            `json:"serial,omitempty"`
	Size   resource.Quantity `json:"size"`
	// +optional
	Model string `json:"model,omitempty"`
	// Kind is NVMe, SSD, HDD or Virtual.
	// +optional
	Kind string `json:"kind,omitempty"`
	// +optional
	Removable bool `json:"removable,omitempty"`
	// HasData: the disk holds partitions or a file system now.
	// +optional
	HasData bool `json:"hasData,omitempty"`
}

// HostNIC is a network interface.
type HostNIC struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
	// +optional
	Addresses []string `json:"addresses,omitempty"`
	// +optional
	SpeedMbps int32 `json:"speedMbps,omitempty"`
	// +optional
	LinkUp bool `json:"linkUp,omitempty"`
	// Uplink: the machine reached Cloister through this card.
	// +optional
	Uplink bool `json:"uplink,omitempty"`
}

// Host is a physical machine Cloister can install as a node. It has one destination: hosted clusters, for which
// spec.approved stands, or the k4all cluster that Cloister runs on. The two rules below decide it in the API server,
// so they hold for two writers at the same moment too.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=cloister
// +kubebuilder:validation:XValidation:rule="!has(self.status) || !has(self.status.k4all) || !has(self.spec) || !has(self.spec.approved) || !self.spec.approved",message="this machine is taken for the k4all cluster that Cloister runs on, so it cannot be approved for hosted clusters"
// +kubebuilder:validation:XValidation:rule="!has(self.status) || !has(self.status.k4all) || !has(self.status.claimedBy)",message="a machine has one destination: a hosted cluster or the k4all cluster that Cloister runs on"
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.status.claimedBy.cluster`
// +kubebuilder:printcolumn:name="CPUs",type=integer,JSONPath=`.status.inventory.cpus`
// +kubebuilder:printcolumn:name="Memory",type=string,JSONPath=`.status.inventory.memory`
// +kubebuilder:printcolumn:name="Seen",type=date,JSONPath=`.status.lastSeen`
type Host struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              HostSpec   `json:"spec,omitempty"`
	Status            HostStatus `json:"status,omitempty"`
}

// HostList is a list of Hosts.
// +kubebuilder:object:root=true
type HostList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Host `json:"items"`
}

// BootMediaSpec describes an ISO (and the matching PXE entry) that turns any machine into a Host. The media
// holds an enrolment token and Cloister's CA, never a cluster credential.
type BootMediaSpec struct {
	// +optional
	Description string `json:"description,omitempty"`
	// +kubebuilder:validation:Enum=x86_64;aarch64
	// +kubebuilder:default=x86_64
	// +optional
	Architecture string `json:"architecture,omitempty"`
	// AutoApprove installs enrolled hosts without asking. Anyone who boots the media gets in: keep it short-lived.
	// +optional
	AutoApprove bool `json:"autoApprove,omitempty"`
	// ReservedFor is copied to the hosts' spec.reservedFor.
	// +optional
	ReservedFor string `json:"reservedFor,omitempty"`
	// Labels copied to the hosts, for a pool's hostSelector.
	// +optional
	HostLabels map[string]string `json:"hostLabels,omitempty"`
	// ExpiresAt is when new enrolments stop. Empty: CloisterConfig's default lifetime from the creation.
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`
	// Network is a static address for the live system, for networks without DHCP: one machine at a time.
	// +optional
	Network *HostNetwork `json:"network,omitempty"`
	// KernelArguments of the live system, as console=ttyS0.
	// +optional
	KernelArguments []string `json:"kernelArguments,omitempty"`
	// SSHAuthorizedKeys of the live system, to look into a machine that does not enrol.
	// +optional
	SSHAuthorizedKeys []string `json:"sshAuthorizedKeys,omitempty"`
	// Revoked stops the media now.
	// +optional
	Revoked bool `json:"revoked,omitempty"`
}

// NetworkStartStatus is how far a start over the network came.
type NetworkStartStatus struct {
	// File that a machine asked for last: ipxe-shim.efi, ipxe.efi and cloister.ipxe on the way to iPXE, boot.ipxe for
	// the script, then kernel, initrd, rootfs and config.ign for the live system.
	File string `json:"file"`
	// At is when.
	At metav1.Time `json:"at"`
}

// BootMediaStatus says whether the media can be downloaded and used.
type BootMediaStatus struct {
	// +kubebuilder:validation:Enum=Preparing;Ready;Expired;Revoked;Failed
	// +optional
	Phase string `json:"phase,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
	// OSVersion of the Fedora CoreOS base image.
	// +optional
	OSVersion string `json:"osVersion,omitempty"`
	// Size of the ISO in bytes.
	// +optional
	Size int64 `json:"size,omitempty"`
	// PXEURL is the iPXE script to chain to.
	// +optional
	PXEURL string `json:"pxeURL,omitempty"`
	// NetworkStart is the last thing a machine asked the boot server for on its way to a start over the network.
	// Empty: no machine has come that far, so the reason lies in the DHCP or the TFTP server.
	// +optional
	NetworkStart *NetworkStartStatus `json:"networkStart,omitempty"`
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`
	// Hosts enrolled with it.
	// +optional
	Hosts int32 `json:"hosts"`
	// DownloadProgress of the base image, 0 to 100.
	// +optional
	DownloadProgress int32 `json:"downloadProgress,omitempty"`
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// BootMedia is an ISO and a PXE entry that enrol physical machines.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=bootmedia,categories=cloister
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Expires",type=string,JSONPath=`.status.expiresAt`
// +kubebuilder:printcolumn:name="Hosts",type=integer,JSONPath=`.status.hosts`
type BootMedia struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              BootMediaSpec   `json:"spec,omitempty"`
	Status            BootMediaStatus `json:"status,omitempty"`
}

// BootMediaList is a list of BootMedia.
// +kubebuilder:object:root=true
type BootMediaList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []BootMedia `json:"items"`
}
