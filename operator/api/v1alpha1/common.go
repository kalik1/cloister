package v1alpha1

// Labels, annotations and names shared by every component.
const (
	// LabelCluster names the HostedCluster an object belongs to. On every object Cloister makes.
	LabelCluster = "cloister.magesgate.com/cluster"
	// LabelPool names the NodePool an object belongs to.
	LabelPool = "cloister.magesgate.com/pool"
	// LabelMachine names the CloisterMachine a pod, VM or host runs.
	LabelMachine = "cloister.magesgate.com/machine"
	// LabelRole is the part an object plays: control-plane, etcd, node, node-vm, autoscaler, ...
	LabelRole = "cloister.magesgate.com/role"
	// LabelManaged marks what Cloister creates.
	LabelManaged = "app.kubernetes.io/managed-by"
	// ManagedBy is LabelManaged's value.
	ManagedBy = "cloister"
	// FieldOwner is the server-side apply field owner.
	FieldOwner = "cloister"
	// Finalizer guards every Cloister object with something to clean up.
	Finalizer = "cloister.magesgate.com/finalizer"
	// AnnotationSnapshotNow on a HostedCluster asks for an etcd snapshot now; its value is any new string.
	AnnotationSnapshotNow = "cloister.magesgate.com/snapshot-now"
	// AnnotationRestoreSnapshot on a HostedCluster puts an etcd snapshot back; its value is the file's name. What
	// changed since is lost, so the present state is saved first. The word "without-saving" after the name goes on
	// when that is not possible, because etcd is down.
	AnnotationRestoreSnapshot = "cloister.magesgate.com/restore-snapshot"
	// AnnotationRotateNow on a NodePool replaces every node once; its value is any new string.
	AnnotationRotateNow = "cloister.magesgate.com/rotate-now"
	// AnnotationReplaceMachine on a NodePool replaces one node; its value is the Machine's name. The controller checks
	// that the Machine is the pool's, acts, and removes the annotation: people need no right on Cluster API's Machines.
	AnnotationReplaceMachine = "cloister.magesgate.com/replace-machine"
	// AnnotationRemoveMachine on a NodePool removes one node and makes the pool one smaller, in the same way.
	AnnotationRemoveMachine = "cloister.magesgate.com/remove-machine"

	// SystemNamespace is where Cloister runs, and where Hosts and BootMedia live.
	SystemNamespace = "cloister-system"
	// ConfigName is the name of the one CloisterConfig.
	ConfigName = "cloister"

	// HeadlampConfigMap is the ConfigMap, in Headlamp's namespace, with the hosted clusters Headlamp lists.
	HeadlampConfigMap = "cloister-clusters"
	// HeadlampConfigKey is its one key: a kubeconfig without credentials.
	HeadlampConfigKey = "config"

	// ProviderVM runs nodes as KubeVirt virtual machines.
	ProviderVM = "vm"
	// ProviderPod runs nodes as pods in a user namespace.
	ProviderPod = "pod"
	// ProviderMetal runs nodes on machines of the Host inventory.
	ProviderMetal = "metal"
)

// ControlPlaneNamespace is the namespace of a cluster's control plane, etcd, keys, NodePools and Cluster API objects.
func ControlPlaneNamespace(cluster string) string { return "cloister-" + cluster }

// NodesNamespace is the namespace of a cluster's node workloads (VMs, node pods). Never any control-plane key.
func NodesNamespace(cluster string) string { return "cloister-" + cluster + "-nodes" }

// Condition types.
const (
	ConditionReady             = "Ready"
	ConditionEngineReady       = "EngineReady"
	ConditionNamespaceReady    = "NamespaceReady"
	ConditionEtcdReady         = "EtcdReady"
	ConditionControlPlaneReady = "ControlPlaneReady"
	ConditionEndpointReady     = "EndpointReady"
	ConditionAddonsReady       = "AddonsReady"
	ConditionNodesReady        = "NodesReady"
	ConditionIsolated          = "Isolated"
	ConditionVersionSupported  = "VersionSupported"
	ConditionBackupReady       = "BackupReady"
	ConditionProviderReady     = "ProviderReady"
	ConditionUpToDate          = "UpToDate"
	ConditionAutoscalerReady   = "AutoscalerReady"
	// ConditionHeadlampList, on the CloisterConfig: the list of clusters for Headlamp is written.
	ConditionHeadlampList = "HeadlampList"
)
