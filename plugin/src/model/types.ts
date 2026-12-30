/*
 * Cloister's objects as plain JSON, one interface per Go type of
 * operator/api (v1alpha1). Every status field may be absent: the operator
 * fills it later than the object appears.
 */

export interface ManagedFieldsEntry {
  manager?: string;
  operation?: string;
  subresource?: string;
  fieldsType?: string;
  fieldsV1?: unknown;
}

export interface ObjectMeta {
  name: string;
  generateName?: string;
  namespace?: string;
  uid?: string;
  resourceVersion?: string;
  generation?: number;
  creationTimestamp?: string;
  deletionTimestamp?: string;
  labels?: Record<string, string>;
  annotations?: Record<string, string>;
  ownerReferences?: { apiVersion?: string; kind: string; name: string; uid?: string }[];
  finalizers?: string[];
  managedFields?: ManagedFieldsEntry[];
}

/** Any Kubernetes object. */
export interface Obj<S = any, T = any> {
  apiVersion?: string;
  kind?: string;
  metadata: ObjectMeta;
  spec?: S;
  status?: T;
}

export interface Condition {
  type: string;
  status: 'True' | 'False' | 'Unknown';
  reason?: string;
  message?: string;
  lastTransitionTime?: string;
  observedGeneration?: number;
}

export const API_GROUP = 'cloister.magesgate.com';
export const API_VERSION = `${API_GROUP}/v1alpha1`;
export const GATEWAY_GROUP = `gateway.${API_GROUP}`;
export const GATEWAY_VERSION = `${GATEWAY_GROUP}/v1alpha1`;

export const LABELS = {
  cluster: `${API_GROUP}/cluster`,
  pool: `${API_GROUP}/pool`,
  machine: `${API_GROUP}/machine`,
  role: `${API_GROUP}/role`,
  managedBy: 'app.kubernetes.io/managed-by',
} as const;

export const ANNOTATIONS = {
  /** On a HostedCluster: take an etcd snapshot now (any new value). */
  snapshotNow: `${API_GROUP}/snapshot-now`,
  /** On a HostedCluster: put a snapshot back; the value is the file's name (src/model/restore.ts). */
  restoreSnapshot: `${API_GROUP}/restore-snapshot`,
  /** On a Host, written by the operator: released from this cluster ("<namespace>/<cluster>"), which it still serves without a new approval. */
  approvedFor: `${API_GROUP}/approved-for`,
  /** On a NodePool: replace every node once (any new value). */
  rotateNow: `${API_GROUP}/rotate-now`,
} as const;

/** Where Cloister runs, and where Hosts and BootMedia live. */
export const SYSTEM_NAMESPACE = 'cloister-system';
/** The name of the one CloisterConfig. */
export const CONFIG_NAME = 'cloister';

/* ---------------------------------------------------------- HostedCluster */

export interface ResourceRequirements {
  requests?: Record<string, string>;
  limits?: Record<string, string>;
}

export interface Toleration {
  key?: string;
  operator?: 'Exists' | 'Equal';
  value?: string;
  effect?: string;
  tolerationSeconds?: number;
}

export interface Taint {
  key: string;
  value?: string;
  effect: 'NoSchedule' | 'PreferNoSchedule' | 'NoExecute';
}

export interface ComponentSpec {
  resources?: ResourceRequirements;
  extraArgs?: string[];
}

export interface OIDCSpec {
  issuerURL: string;
  clientID: string;
  usernameClaim?: string;
  usernamePrefix?: string;
  groupsClaim?: string;
  groupsPrefix?: string;
}

export interface ControlPlaneSpec {
  replicas?: number;
  apiServer?: ComponentSpec;
  controllerManager?: ComponentSpec;
  scheduler?: ComponentSpec;
  extraCertSANs?: string[];
  oidc?: OIDCSpec;
  nodeSelector?: Record<string, string>;
  tolerations?: Toleration[];
}

export interface SnapshotSpec {
  enabled?: boolean;
  schedule?: string;
  keep?: number;
  storageClassName?: string;
  size?: string;
}

export interface EtcdSpec {
  replicas?: number;
  storageClassName?: string;
  size?: string;
  resources?: ResourceRequirements;
  snapshots?: SnapshotSpec;
}

export type EndpointType = 'NodePort' | 'LoadBalancer' | 'Passthrough';

export interface EndpointSpec {
  type?: EndpointType;
  hostname?: string;
  address?: string;
  port?: number;
  loadBalancerClass?: string;
  allowedCIDRs?: string[];
}

export type CNIType = 'Calico' | 'Flannel' | 'None';

export interface NetworkingSpec {
  podCIDR?: string;
  serviceCIDR?: string;
  dnsDomain?: string;
  cni?: CNIType;
}

export interface QuotaSpec {
  cpu?: string | number;
  memory?: string | number;
  storage?: string | number;
  nodes?: number;
}

export interface IsolationSpec {
  networkPolicies?: boolean;
  blockedCIDRs?: string[];
  allowedCIDRs?: string[];
  allowSharedKernel?: boolean;
  /** Other networks node VMs may join, as "namespace/name" (a name alone: the nodes namespace). Network policies do not bind them. */
  allowedNetworks?: string[];
  /** RuntimeClasses of this cluster that node pods may name. */
  allowedRuntimeClasses?: string[];
  quota?: QuotaSpec;
}

export interface ManifestRef {
  configMapName: string;
}

export interface AddonsSpec {
  metricsServer?: boolean;
  loadBalancer?: boolean;
  /** How many Services are published at most (10 when left out). */
  maxLoadBalancers?: number;
  localStorage?: boolean;
  manifests?: ManifestRef[];
}

export interface Subject {
  kind: 'User' | 'Group' | 'ServiceAccount';
  name: string;
  namespace?: string;
  apiGroup?: string;
}

export interface AccessSpec {
  admins?: Subject[];
  viewers?: Subject[];
  /** The cluster is in Headlamp's own list of clusters, next to this one. */
  listInHeadlamp?: boolean;
}

export interface HostedClusterSpec {
  displayName?: string;
  description?: string;
  kubernetesVersion: string;
  controlPlane?: ControlPlaneSpec;
  etcd?: EtcdSpec;
  endpoint?: EndpointSpec;
  networking?: NetworkingSpec;
  isolation?: IsolationSpec;
  addons?: AddonsSpec;
  access?: AccessSpec;
  infrastructureProvider?: string;
  paused?: boolean;
  deletionProtection?: boolean;
}

export type ClusterPhase = 'Pending' | 'Provisioning' | 'Ready' | 'Upgrading' | 'Restoring' | 'Degraded' | 'Paused' | 'Deleting' | 'Failed';

export interface VersionRecord {
  version: string;
  startedAt?: string;
  completedAt?: string;
}

export interface ReplicaStatus {
  desired: number;
  ready: number;
}

export interface SnapshotRecord {
  time?: string;
  result: 'Succeeded' | 'Failed' | 'Running';
  message?: string;
}

/** One snapshot on the volume. */
export interface SnapshotFile {
  name: string;
  time: string;
  sizeBytes?: number;
}

export type RestoreStep = 'Saving' | 'Checking' | 'Stopping' | 'Writing' | 'Starting';

export interface RestoreRecord {
  snapshot: string;
  startedAt: string;
  completedAt?: string;
  result: 'Running' | 'Succeeded' | 'Failed';
  step?: RestoreStep;
  /** The state before it was not saved by this restore. */
  withoutSaving?: boolean;
  message?: string;
}

export interface EtcdStatus extends Partial<ReplicaStatus> {
  lastSnapshot?: SnapshotRecord;
  /** The files there are, newest first. */
  snapshots?: SnapshotFile[];
  /** The last restore, or the one that runs. */
  restore?: RestoreRecord;
}

export interface AddonStatus {
  name: string;
  version?: string;
  ready: boolean;
  message?: string;
}

/** When a certificate of the control plane ends (reported by the operator: the console never reads the Secrets). */
export interface CertificateStatus {
  name: string;
  notAfter: string;
  renewsAt?: string;
  message?: string;
}

export interface HostedClusterStatus {
  phase?: ClusterPhase;
  message?: string;
  observedGeneration?: number;
  version?: string;
  versionHistory?: VersionRecord[];
  controlPlaneNamespace?: string;
  nodesNamespace?: string;
  endpoint?: string;
  controlPlane?: ReplicaStatus;
  etcd?: EtcdStatus;
  nodes?: ReplicaStatus;
  pools?: number;
  capacity?: Record<string, string>;
  isolation?: IsolationLevel;
  addons?: AddonStatus[];
  certificates?: CertificateStatus[];
  conditions?: Condition[];
}

export type HostedCluster = Obj<HostedClusterSpec, HostedClusterStatus> & { spec: HostedClusterSpec };

/* --------------------------------------------------------------- NodePool */

export interface AutoscalingSpec {
  min: number;
  max: number;
}

export interface RolloutSpec {
  maxSurge?: number | string;
  maxUnavailable?: number | string;
  drainTimeoutSeconds?: number;
}

export interface HealthCheckSpec {
  enabled?: boolean;
  unhealthyAfterSeconds?: number;
  startupTimeoutSeconds?: number;
  maxUnhealthy?: number | string;
}

export interface NodePoolSpec {
  clusterName: string;
  provider: string;
  replicas?: number;
  autoscaling?: AutoscalingSpec;
  kubernetesVersion?: string;
  parameters?: Record<string, any>;
  labels?: Record<string, string>;
  taints?: Taint[];
  rollout?: RolloutSpec;
  healthCheck?: HealthCheckSpec;
  sshAuthorizedKeys?: string[];
  preJoinCommands?: string[];
  postJoinCommands?: string[];
  paused?: boolean;
}

export type PoolPhase = 'Pending' | 'Scaling' | 'Updating' | 'Ready' | 'Degraded' | 'Paused' | 'Blocked' | 'Deleting';

export interface MachineStatus {
  name: string;
  /** Cluster API's: Pending, Provisioning, Provisioned, Running, Deleting, Failed. */
  phase?: string;
  nodeName?: string;
  ready: boolean;
  version?: string;
  addresses?: string[];
  /** VirtualMachine/<ns>/<name>, Pod/<ns>/<name> or Host/<ns>/<name>. */
  workload?: string;
  upToDate: boolean;
  createdAt?: string;
  message?: string;
}

export interface NodePoolStatus {
  phase?: PoolPhase;
  message?: string;
  observedGeneration?: number;
  replicas?: number;
  readyReplicas?: number;
  upToDateReplicas?: number;
  selector?: string;
  version?: string;
  machines?: MachineStatus[];
  conditions?: Condition[];
}

export type NodePool = Obj<NodePoolSpec, NodePoolStatus> & { spec: NodePoolSpec };

/* ----------------------------------------------------------- NodeProvider */

export type IsolationLevel = 'Machine' | 'VirtualMachine' | 'SharedKernel' | 'External';
export type ProviderType = 'BuiltIn' | 'ClusterAPI';

export interface ProviderIsolation {
  level: IsolationLevel;
  summary?: string;
}

export interface Requirement {
  apiVersion: string;
  kind: string;
  reason?: string;
}

export interface TemplateSpec {
  apiVersion: string;
  kind: string;
  spec: any;
}

export interface NodeProviderSpec {
  displayName: string;
  description?: string;
  icon?: string;
  docsURL?: string;
  type: ProviderType;
  driver?: 'vm' | 'pod' | 'metal';
  enabled?: boolean;
  isolation: ProviderIsolation;
  requirements?: Requirement[];
  clusterTemplate?: TemplateSpec;
  machineTemplate?: TemplateSpec;
  /** OpenAPI v3 schema of NodePool.spec.parameters. */
  parametersSchema?: any;
  preJoinCommands?: string[];
}

export interface NodeProviderStatus {
  ready?: boolean;
  missing?: string[];
  pools?: number;
  conditions?: Condition[];
}

export type NodeProvider = Obj<NodeProviderSpec, NodeProviderStatus> & { spec: NodeProviderSpec };

/* ------------------------------------------------------- Host, BootMedia */

export interface HostNetwork {
  interface?: string;
  address: string;
  gateway?: string;
  dns?: string[];
  vlan?: number;
}

export interface BMCSpec {
  address: string;
  credentialsSecretName: string;
  insecureSkipVerify?: boolean;
}

export interface HostSpec {
  approved?: boolean;
  hostname?: string;
  installDisk?: string;
  reservedFor?: string;
  network?: HostNetwork;
  bmc?: BMCSpec;
  maintenance?: boolean;
  wipeOnRelease?: boolean;
}

export type HostPhase = 'Discovered' | 'Available' | 'Claimed' | 'Installing' | 'Rebooting' | 'Joined' | 'Releasing' | 'Maintenance' | 'Offline' | 'Failed';

export interface HostClaim {
  cluster: string;
  pool: string;
  namespace: string;
  machine: string;
}

export interface HostDisk {
  name: string;
  byID?: string;
  size: string;
  model?: string;
  kind?: string;
  removable?: boolean;
  hasData?: boolean;
}

export interface HostNIC {
  name: string;
  mac: string;
  addresses?: string[];
  speedMbps?: number;
  linkUp?: boolean;
}

export interface HostInventory {
  manufacturer?: string;
  product?: string;
  serialNumber?: string;
  systemUUID?: string;
  architecture?: 'amd64' | 'arm64';
  cpuModel?: string;
  cpus?: number;
  memory?: string;
  firmware?: string;
  virtual?: boolean;
  disks?: HostDisk[];
  nics?: HostNIC[];
  gpus?: string[];
}

export interface HostStatus {
  phase?: HostPhase;
  message?: string;
  progress?: number;
  lastSeen?: string;
  bootMedia?: string;
  claimedBy?: HostClaim;
  inventory?: HostInventory;
  poweredOn?: boolean;
  conditions?: Condition[];
}

export type Host = Obj<HostSpec, HostStatus>;

export interface BootMediaSpec {
  description?: string;
  architecture?: 'x86_64' | 'aarch64';
  autoApprove?: boolean;
  reservedFor?: string;
  hostLabels?: Record<string, string>;
  expiresAt?: string;
  network?: HostNetwork;
  kernelArguments?: string[];
  sshAuthorizedKeys?: string[];
  revoked?: boolean;
}

export type BootMediaPhase = 'Preparing' | 'Ready' | 'Expired' | 'Revoked' | 'Failed';

export interface BootMediaStatus {
  phase?: BootMediaPhase;
  message?: string;
  osVersion?: string;
  size?: number;
  pxeURL?: string;
  /** The last thing a machine asked the boot server for on its way to a network start. */
  networkStart?: { file: string; at: string };
  expiresAt?: string;
  hosts?: number;
  downloadProgress?: number;
  conditions?: Condition[];
}

export type BootMedia = Obj<BootMediaSpec, BootMediaStatus>;

/* --------------------------------------------------------- CloisterConfig */

export interface DefaultsSpec {
  kubernetesVersion?: string;
  storageClassName?: string;
  endpoint?: EndpointType;
  sshAuthorizedKeys?: string[];
}

export interface MetalConfig {
  enabled?: boolean;
  externalURL?: string;
  mediaLifetimeHours?: number;
  stream?: 'stable' | 'testing' | 'next';
}

export interface CloisterConfigSpec {
  defaults?: DefaultsSpec;
  managementCIDRs?: string[];
  nodeAddress?: string;
  ingressDomain?: string;
  metal?: MetalConfig;
}

export interface PlatformStatus {
  k4all?: boolean;
  k4allVersion?: string;
  kubeVirt?: boolean;
  loadBalancer?: string;
  traefik?: boolean;
  networkPolicyEngine?: string;
  userNamespaces?: boolean;
  ingressDomain?: string;
  nodeAddress?: string;
  defaultStorageClass?: string;
  managementCIDRs?: string[];
}

/** The list of hosted clusters that Cloister keeps for Headlamp. */
export interface HeadlampStatus {
  namespace: string;
  configMap: string;
  /** The name Headlamp gives this cluster: a hosted cluster of that name cannot be listed. */
  clusterName: string;
  clusters?: string[];
}

export interface CloisterConfigStatus {
  version?: string;
  engine?: AddonStatus[];
  kubernetesVersions?: string[];
  platform?: PlatformStatus;
  bootURL?: string;
  /** Absent: this Cloister keeps no list for Headlamp (an older one, or installed without Headlamp's namespace). */
  headlamp?: HeadlampStatus;
  conditions?: Condition[];
}

export type CloisterConfig = Obj<CloisterConfigSpec, CloisterConfigStatus>;

export function condition(o: { status?: { conditions?: Condition[] } } | null | undefined, type: string): Condition | undefined {
  return o?.status?.conditions?.find(c => c.type === type);
}
