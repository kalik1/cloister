// Package protocol is what the boot server and the agent on a machine say to each other, as JSON over HTTPS. The
// agent trusts only the CA of its boot media; the server knows the agent by its host's credential.
package protocol

import (
	"encoding/json"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Paths of the boot server's agent API.
const (
	PathEnrol   = "/agent/v1/enrol"
	PathReport  = "/agent/v1/report"
	PathInstall = "/agent/v1/install"
	// The three requests of a machine that becomes a node of the k4all cluster: what to start, the kickstart (once),
	// and the last question before the installer starts.
	PathInstaller      = "/agent/v1/installer"
	PathInstallerData  = "/agent/v1/installer/data"
	PathInstallerStart = "/agent/v1/installer/start"
	// PathBinary + architecture (amd64, arm64) is the agent itself; + ".sha256" its checksum.
	PathBinary = "/agent/v1/binary/"
)

// AgentConfigPath is where the boot media leaves the agent's settings in the live system.
const AgentConfigPath = "/etc/cloister/agent.json"

// AgentConfig is the content of AgentConfigPath.
type AgentConfig struct {
	// URL of the boot server.
	URL string `json:"url"`
	// CAFile holds the only CA the agent trusts.
	CAFile string `json:"caFile"`
	// Token of the boot media, good for enrolling and nothing else.
	Token string `json:"token"`
}

// EnrolRequest asks for a place in the inventory.
type EnrolRequest struct {
	Token     string                 `json:"token"`
	Inventory v1alpha1.HostInventory `json:"inventory"`
}

// EnrolResponse is the machine's identity until it restarts.
type EnrolResponse struct {
	Host       string `json:"host"`
	Credential string `json:"credential"`
}

// Event is what happened on the machine since its last report.
type Event string

// Events of a machine.
const (
	EventNone       Event = ""
	EventProgress   Event = "progress"
	EventWritten    Event = "written"
	EventFailed     Event = "failed"
	EventWiped      Event = "wiped"
	EventWipeFailed Event = "wipeFailed"
)

// Report is the agent's heartbeat.
type Report struct {
	// Inventory, when it changed.
	Inventory *v1alpha1.HostInventory `json:"inventory,omitempty"`
	Event     Event                   `json:"event,omitempty"`
	// Task is the id of the installation or the wipe the event is about.
	Task     string `json:"task,omitempty"`
	Progress int32  `json:"progress,omitempty"`
	Message  string `json:"message,omitempty"`
}

// Action is what the machine must do next.
type Action string

// Actions for a machine.
const (
	ActionWait Action = "wait"
	// ActionInstall: ask PathInstall for the installation, then do it.
	ActionInstall Action = "install"
	// ActionWipe erases Disk, which holds an old node.
	ActionWipe Action = "wipe"
	// ActionBootDisk: the node is on Disk and the machine started from the media by mistake.
	ActionBootDisk Action = "bootDisk"
	// ActionInstaller: ask PathInstaller, then start the installer of k4all.
	ActionInstaller Action = "installer"
)

// Instruction answers a report.
type Instruction struct {
	Action Action `json:"action"`
	// Message is shown on the machine's screen.
	Message string `json:"message,omitempty"`
	Task    string `json:"task,omitempty"`
	Disk    *Disk  `json:"disk,omitempty"`
}

// Disk names one disk so that a machine that counted its disks anew cannot take another for it.
type Disk struct {
	Name  string `json:"name"`
	ByID  string `json:"byID,omitempty"`
	Bytes int64  `json:"bytes"`
}

// InstallRequest asks for the installation the server announced.
type InstallRequest struct {
	Task string `json:"task"`
}

// Installation is given once.
type Installation struct {
	Task     string          `json:"task"`
	Disk     Disk            `json:"disk"`
	Ignition json.RawMessage `json:"ignition"`
}

// Installer is what the live system needs to start the installer of k4all. Nothing in it is secret.
type Installer struct {
	Task string               `json:"task"`
	Disk k4allv1.ApprovedDisk `json:"disk"`
	// MinMemory in bytes.
	MinMemory int64         `json:"minMemory"`
	Kernel    InstallerFile `json:"kernel"`
	Initrd    InstallerFile `json:"initrd"`
	// Arguments of the installer's kernel.
	Arguments []string `json:"arguments"`
}

// InstallerFile is fetched from the boot server and checked against its checksum before it is used.
type InstallerFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// InstallerData is given once. It holds the join data of the cluster that Cloister runs on: never log it.
type InstallerData struct {
	Kickstart []byte `json:"kickstart"`
}

// KickstartPath is where the live system puts the kickstart in the installer's initrd.
const KickstartPath = "k4all-ks.cfg"

// PathInstallerReport + one of these events is where the kickstart reports, with its one-time token.
const (
	PathInstallerReport = "/installer/v1/"

	InstallerStarted  = "started"
	InstallerProgress = "progress"
	InstallerFailed   = "failed"
	InstallerWritten  = "written"
)

// Error is the body of every answer that is not a success.
type Error struct {
	Error string `json:"error"`
}
