/*
 * A small management cluster with hosted clusters in every state, for
 * tests of both models and views, with no cluster behind. Builders take
 * overrides; `fixtureLists()` is a whole scene. Times are relative to NOW.
 */

import { cpNamespace, nodesNamespace } from './names';
import { API_VERSION, BootMedia, CloisterConfig, Condition, Host, HostedCluster, HostedClusterSpec, HostedClusterStatus, LABELS, MachineStatus, NodePool, NodePoolSpec, NodePoolStatus, NodeProvider, Obj, SYSTEM_NAMESPACE } from './types';

export const NOW = Date.parse('2026-12-17T12:00:00Z');
const ago = (minutes: number) => new Date(NOW - minutes * 60_000).toISOString();
let uid = 0;
const meta = (name: string, namespace?: string, createdMinutes = 60 * 24 * 10) => ({ name, ...(namespace ? { namespace } : {}), uid: `uid-${++uid}`, resourceVersion: String(1000 + uid), generation: 1, creationTimestamp: ago(createdMinutes) });

export const cond = (type: string, status: Condition['status'], message = '', reason = status === 'True' ? 'Ok' : 'Waiting'): Condition => ({ type, status, reason, message, lastTransitionTime: ago(30) });

const ALL_TRUE = ['EngineReady', 'VersionSupported', 'NamespaceReady', 'EtcdReady', 'ControlPlaneReady', 'EndpointReady', 'AddonsReady', 'NodesReady', 'Isolated', 'Ready'];

export function hostedCluster(name: string, spec: Partial<HostedClusterSpec> = {}, status: Partial<HostedClusterStatus> = {}): HostedCluster {
  const version = spec.kubernetesVersion ?? 'v1.34.2';
  return {
    apiVersion: API_VERSION,
    kind: 'HostedCluster',
    metadata: meta(name),
    spec: {
      kubernetesVersion: version,
      controlPlane: { replicas: 1 },
      etcd: { replicas: 1, size: '4Gi', snapshots: { enabled: true, schedule: '0 */6 * * *', keep: 8, size: '5Gi' } },
      endpoint: { type: 'NodePort' },
      networking: { podCIDR: '10.244.0.0/16', serviceCIDR: '10.112.0.0/16', dnsDomain: 'cluster.local', cni: 'Calico' },
      isolation: { networkPolicies: true, blockedCIDRs: ['192.168.0.0/16'] },
      addons: { metricsServer: true },
      ...spec,
    },
    status: {
      phase: 'Ready',
      message: 'The cluster is ready.',
      observedGeneration: 1,
      version,
      versionHistory: [{ version, startedAt: ago(14400), completedAt: ago(14390) }],
      controlPlaneNamespace: cpNamespace(name),
      nodesNamespace: nodesNamespace(name),
      endpoint: 'https://192.0.2.10:31443',
      controlPlane: { desired: 1, ready: 1 },
      etcd: { desired: 1, ready: 1, lastSnapshot: { time: ago(120), result: 'Succeeded' } },
      nodes: { desired: 3, ready: 3 },
      pools: 1,
      capacity: { cpu: '6', memory: '12Gi', pods: '330' },
      isolation: 'VirtualMachine',
      addons: [
        { name: 'coredns', version: 'v1.12.1', ready: true },
        { name: 'calico', version: 'v3.31.0', ready: true },
      ],
      conditions: ALL_TRUE.map(t => cond(t, 'True')),
      ...status,
    },
  };
}

export function machine(name: string, over: Partial<MachineStatus> = {}): MachineStatus {
  return { name, phase: 'Running', nodeName: name, ready: true, version: 'v1.34.2', addresses: ['10.0.2.15'], upToDate: true, createdAt: ago(600), ...over };
}

export function nodePool(cluster: string, name: string, spec: Partial<NodePoolSpec> = {}, status: Partial<NodePoolStatus> = {}): NodePool {
  const provider = spec.provider ?? 'vm';
  const replicas = spec.replicas ?? 3;
  const kind = provider === 'pod' ? 'Pod' : provider === 'metal' ? 'Host' : 'VirtualMachine';
  const machines = Array.from({ length: replicas }, (_x, i) => {
    const m = `${cluster}-${name}-${['x7k2p', 'm4q9z', 'b2w8t', 'h6n3r', 'v9c5j'][i] ?? `n${i}`}`;
    return machine(m, { workload: `${kind}/${provider === 'metal' ? SYSTEM_NAMESPACE : nodesNamespace(cluster)}/${m}` });
  });
  return {
    apiVersion: API_VERSION,
    kind: 'NodePool',
    metadata: { ...meta(name, cpNamespace(cluster)), labels: { [LABELS.cluster]: cluster } },
    spec: {
      clusterName: cluster,
      provider,
      replicas,
      parameters: provider === 'vm' ? { cores: 2, memory: '4Gi', diskSize: '20Gi' } : {},
      rollout: { maxSurge: 1, maxUnavailable: 0, drainTimeoutSeconds: 600 },
      healthCheck: { enabled: true, unhealthyAfterSeconds: 300, startupTimeoutSeconds: 1200, maxUnhealthy: '40%' },
      ...spec,
    },
    status: { phase: 'Ready', message: 'Every node is ready.', observedGeneration: 1, replicas, readyReplicas: replicas, upToDateReplicas: replicas, version: 'v1.34.2', machines, conditions: [cond('Ready', 'True')], ...status },
  };
}

export const PROVIDERS: NodeProvider[] = [
  {
    apiVersion: API_VERSION,
    kind: 'NodeProvider',
    metadata: meta('vm'),
    spec: {
      displayName: 'Virtual machines',
      description: 'Nodes are KubeVirt virtual machines of this cluster.',
      icon: 'monitor',
      type: 'BuiltIn',
      driver: 'vm',
      enabled: true,
      isolation: { level: 'VirtualMachine', summary: 'Each node has its own kernel.' },
      requirements: [{ apiVersion: 'kubevirt.io/v1', kind: 'VirtualMachine', reason: 'KubeVirt runs the virtual machines.' }],
      parametersSchema: {
        type: 'object',
        required: ['cores', 'memory', 'diskSize'],
        properties: {
          cores: { type: 'integer', title: 'CPUs', default: 2, minimum: 1, maximum: 64 },
          memory: { type: 'string', title: 'Memory', default: '4Gi', 'x-cloister-widget': 'quantity' },
          diskSize: { type: 'string', title: 'Disk', default: '20Gi', 'x-cloister-widget': 'quantity' },
          storageClassName: { type: 'string', title: 'Storage class', 'x-cloister-widget': 'storageClass' },
        },
      },
    },
    status: { ready: true, pools: 2 },
  },
  {
    apiVersion: API_VERSION,
    kind: 'NodeProvider',
    metadata: meta('pod'),
    spec: {
      displayName: 'Pods',
      description: 'Nodes are pods in a user namespace. Fast to start; they share the kernel.',
      icon: 'cube-outline',
      type: 'BuiltIn',
      driver: 'pod',
      enabled: true,
      isolation: { level: 'SharedKernel', summary: "The nodes share this cluster's kernel." },
      parametersSchema: { type: 'object', properties: { cpu: { type: 'string', title: 'CPUs', default: '2' }, memory: { type: 'string', title: 'Memory', default: '4Gi' } } },
    },
    status: { ready: true, pools: 1 },
  },
  {
    apiVersion: API_VERSION,
    kind: 'NodeProvider',
    metadata: meta('metal'),
    spec: { displayName: 'Physical machines', description: 'Nodes are machines of the Host inventory.', icon: 'server', type: 'BuiltIn', driver: 'metal', enabled: true, isolation: { level: 'Machine', summary: 'Each node is a machine of its own.' } },
    status: { ready: false, missing: ['the boot server'], pools: 0 },
  },
];

export function host(name: string, over: Partial<Host['status']> = {}, spec: Host['spec'] = {}): Host {
  return {
    apiVersion: API_VERSION,
    kind: 'Host',
    metadata: meta(name, SYSTEM_NAMESPACE),
    spec,
    status: {
      phase: 'Available',
      lastSeen: ago(1),
      bootMedia: 'lab-usb',
      inventory: {
        manufacturer: 'Dell Inc.',
        product: 'OptiPlex 7060',
        serialNumber: '7XK2P13',
        architecture: 'amd64',
        cpuModel: 'Intel(R) Core(TM) i7-8700',
        cpus: 12,
        memory: '32Gi',
        firmware: 'UEFI',
        disks: [
          { name: 'nvme0n1', byID: '/dev/disk/by-id/nvme-eui.0025385b71b0d2a1', size: '512Gi', model: 'Samsung SSD 970 PRO', kind: 'NVMe', hasData: true },
          { name: 'sda', size: '64Gi', model: 'USB stick', kind: 'SSD', removable: true },
        ],
        nics: [{ name: 'eno1', mac: '02:00:00:00:00:01', addresses: ['192.0.2.31'], speedMbps: 1000, linkUp: true }],
      },
      ...over,
    },
  };
}

export function bootMedia(name: string, over: Partial<BootMedia['status']> = {}, spec: BootMedia['spec'] = {}): BootMedia {
  return {
    apiVersion: API_VERSION,
    kind: 'BootMedia',
    metadata: meta(name, SYSTEM_NAMESPACE),
    spec: { architecture: 'x86_64', ...spec },
    status: { phase: 'Ready', osVersion: '43.20261201.3.0', size: 1_020_000_000, pxeURL: 'https://192.0.2.10:30443/pxe/abc', expiresAt: ago(-60 * 24 * 3), hosts: 1, ...over },
  };
}

export const CONFIG: CloisterConfig = {
  apiVersion: API_VERSION,
  kind: 'CloisterConfig',
  metadata: meta('cloister'),
  spec: { defaults: {}, metal: { enabled: true, stream: 'stable', mediaLifetimeHours: 168 } },
  status: {
    version: 'v0.1.0',
    engine: [
      { name: 'cluster-api', version: 'v1.14.0', ready: true },
      { name: 'kubeadm-bootstrap', version: 'v1.14.0', ready: true },
      { name: 'kamaji', version: 'v1.0.0', ready: true },
      { name: 'cert-manager', version: 'v1.19.1', ready: true },
    ],
    kubernetesVersions: ['v1.35.0', 'v1.34.3', 'v1.34.2', 'v1.33.6'],
    platform: {
      k4all: false,
      kubeVirt: true,
      loadBalancer: 'MetalLB',
      traefik: true,
      networkPolicyEngine: 'Calico',
      userNamespaces: true,
      ingressDomain: 'lab.example',
      nodeAddress: '192.0.2.10',
      defaultStorageClass: 'topolvm-provisioner',
      managementCIDRs: ['10.128.0.0/14', '172.30.0.0/16', '192.0.2.10/32'],
    },
    bootURL: 'https://192.0.2.10:30443',
    headlamp: { namespace: 'headlamp', configMap: 'cloister-clusters', clusterName: 'main' },
  },
};

export const STORAGE_CLASSES: Obj[] = [
  { apiVersion: 'storage.k8s.io/v1', kind: 'StorageClass', metadata: { ...meta('topolvm-provisioner'), annotations: { 'storageclass.kubernetes.io/is-default-class': 'true' } }, provisioner: 'topolvm.io' } as Obj,
  { apiVersion: 'storage.k8s.io/v1', kind: 'StorageClass', metadata: meta('ceph-rbd'), provisioner: 'rook-ceph.rbd.csi.ceph.com' } as Obj,
];

/** A management node: 16 CPUs, 64 GiB. */
export const managementNode = (name: string): Obj => ({
  apiVersion: 'v1',
  kind: 'Node',
  metadata: meta(name),
  status: { allocatable: { cpu: '16', memory: '64Gi', pods: '250' }, capacity: { cpu: '16', memory: '64Gi', pods: '250' }, conditions: [{ type: 'Ready', status: 'True' }] },
});

/** A pod of a hosted cluster here. */
export function clusterPod(cluster: string, name: string, role: string, o: { cpu?: string; memory?: string; namespace?: string; ready?: boolean; restarts?: number } = {}): Obj {
  const ready = o.ready ?? true;
  return {
    apiVersion: 'v1',
    kind: 'Pod',
    metadata: { ...meta(name, o.namespace ?? cpNamespace(cluster)), labels: { [LABELS.cluster]: cluster, [LABELS.role]: role } },
    spec: { nodeName: 'node-1', containers: [{ name: role, image: `example/${role}:v1`, resources: { requests: { cpu: o.cpu ?? '250m', memory: o.memory ?? '512Mi' } } }] },
    status: {
      phase: 'Running',
      startTime: ago(600),
      conditions: [{ type: 'Ready', status: ready ? 'True' : 'False' }],
      containerStatuses: [{ name: role, ready, restartCount: o.restarts ?? 0, state: ready ? { running: { startedAt: ago(600) } } : { waiting: { reason: 'CrashLoopBackOff' } } }],
    },
  };
}

/** The scene: a healthy cluster of virtual machines, one of pods that is degraded, one being built, and hosts. */
export function fixtureLists() {
  const broken = nodePool('sandbox', 'pods', { provider: 'pod', replicas: 2 });
  broken.status = {
    ...broken.status,
    phase: 'Degraded',
    message: 'One node is not ready.',
    readyReplicas: 1,
    machines: broken.status!.machines!.map((m, i) => (i ? m : { ...m, ready: false, message: 'The kubelet stopped posting its status.' })),
  };
  return {
    clusters: [
      hostedCluster('demo', { displayName: 'Demo', description: 'Shown to visitors' }),
      hostedCluster(
        'sandbox',
        { isolation: { networkPolicies: true, allowSharedKernel: true } },
        { phase: 'Degraded', message: 'One node of pool pods is not ready.', isolation: 'SharedKernel', nodes: { desired: 2, ready: 1 }, conditions: ALL_TRUE.map(t => cond(t, t === 'NodesReady' || t === 'Ready' ? 'False' : 'True', t === 'NodesReady' ? '1 of 2 nodes is ready.' : '')) }
      ),
      hostedCluster('next', { kubernetesVersion: 'v1.35.0' }, { phase: 'Provisioning', message: 'Waiting for etcd to start.', version: undefined, versionHistory: [], endpoint: undefined, nodes: { desired: 2, ready: 0 }, isolation: undefined, conditions: [cond('EngineReady', 'True'), cond('NamespaceReady', 'True'), cond('EtcdReady', 'False', '0 of 1 members are ready.'), cond('Ready', 'False')] }),
    ],
    pools: [nodePool('demo', 'workers'), broken, nodePool('next', 'workers', { replicas: 2 }, { phase: 'Pending', message: 'Waiting for the control plane.', machines: [], replicas: 0, readyReplicas: 0, upToDateReplicas: 0 })],
    providers: PROVIDERS,
    hosts: [host('dell-7xk2p13', { phase: 'Discovered', message: 'Waiting for approval.' }), host('hp-czc1', { phase: 'Available' }, { approved: true })],
    media: [bootMedia('lab-usb')],
    configs: [CONFIG],
    pods: [clusterPod('demo', 'demo-cp-5d8f7-abcde', 'control-plane', { cpu: '500m', memory: '1Gi' }), clusterPod('demo', 'demo-etcd-0', 'etcd'), clusterPod('demo', 'virt-launcher-demo-workers-x7k2p', 'node', { cpu: '2', memory: '4Gi', namespace: nodesNamespace('demo') })],
    nodes: [managementNode('node-1')],
    namespaces: [cpNamespace('demo'), nodesNamespace('demo')].map((n): Obj => ({ apiVersion: 'v1', kind: 'Namespace', metadata: meta(n) })),
    storageClasses: STORAGE_CLASSES,
  };
}
