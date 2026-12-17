import { capacityOf, controlPlaneFootprint, footprintWords, nodeNeeds, placeable } from './clusterSpecCapacity';
import { NodeProvider, Obj } from './types';

const GIB = 2 ** 30;
const provider = (driver?: 'vm' | 'pod' | 'metal'): NodeProvider => ({ metadata: { name: driver ?? 'aws' }, spec: { displayName: '', type: driver ? 'BuiltIn' : 'ClusterAPI', driver, isolation: { level: 'VirtualMachine' } } });
const node = (name: string, cpu: string, memory: string, extra = {}): Obj => ({ metadata: { name }, spec: extra, status: { allocatable: { cpu, memory } } });
const pod = (nodeName: string, cpu: string, memory: string, phase = 'Running', init?: string): Obj => ({
  metadata: { name: 'p' },
  spec: { nodeName, containers: [{ resources: { requests: { cpu, memory } } }], initContainers: init ? [{ resources: { requests: { memory: init } } }] : [] },
  status: { phase },
});

describe('the control plane', () => {
  it('takes the operator defaults, times the replicas, plus the volumes', () => {
    const one = controlPlaneFootprint({ kubernetesVersion: 'v1.34.2' });
    expect(one.cpu).toBeCloseTo(0.55);
    expect(one.memory).toBe(GIB);
    expect(one.storage).toBe(4 * GIB);
    const ha = controlPlaneFootprint({ kubernetesVersion: 'v1.34.2', controlPlane: { replicas: 3 }, etcd: { replicas: 3, size: '8Gi', snapshots: { enabled: true, size: '10Gi' } } });
    expect(ha.memory).toBe(3 * GIB);
    expect(ha.storage).toBe(34 * GIB);
  });
  it('follows the requests of the spec, and a limit without a request', () => {
    const f = controlPlaneFootprint({ kubernetesVersion: 'v1.34.2', controlPlane: { apiServer: { resources: { requests: { memory: '2Gi' } } } }, etcd: { resources: { limits: { memory: '1Gi' } } } });
    expect(f.memory).toBe(3 * GIB + 256 * 2 ** 20);
  });
});

describe('nodes', () => {
  it('a VM shares its CPUs unless they are dedicated; a pod keeps its disk on the node', () => {
    expect(nodeNeeds(provider('vm'), { cores: 4, memory: '8Gi' })).toEqual({ cpu: 4, memory: 8 * GIB, storage: 20 * GIB, cpuShared: true });
    expect(nodeNeeds(provider('vm'), { dedicatedCPU: true })?.cpuShared).toBe(false);
    expect(nodeNeeds(provider('pod'), {})).toEqual({ cpu: 2, memory: 4 * GIB, storage: 0, cpuShared: false });
    expect(nodeNeeds(provider('pod'), { storageClassName: 'fast' })?.storage).toBe(20 * GIB);
  });
  it('physical and cloud machines take nothing here', () => expect([nodeNeeds(provider('metal'), {}), nodeNeeds(provider(), {}), nodeNeeds(undefined, {})]).toEqual([null, null, null]));
});

describe('what is free', () => {
  const nodes = [node('a', '8', '16Gi'), node('b', '4', '8Gi'), node('c', '8', '64Gi', { unschedulable: true }), node('d', '8', '64Gi', { taints: [{ key: 'x', effect: 'NoSchedule' }] })];
  const c = capacityOf(nodes, [pod('a', '500m', '2Gi'), pod('a', '1', '1Gi', 'Succeeded'), pod('b', '1', '1Gi', 'Running', '3Gi')]);
  it('counts schedulable nodes less the requests of running pods', () => {
    expect(c.nodes).toEqual([
      { name: 'a', cpu: 7.5, memory: 14 * GIB, storage: 0 },
      { name: 'b', cpu: 3, memory: 5 * GIB, storage: 0 },
    ]);
    expect(c.free.memory).toBe(19 * GIB);
    expect(c.total.memory).toBe(24 * GIB);
  });
  it('a node must fit on one node, not on the sum', () => {
    const need = { cpu: 2, memory: 6 * GIB, storage: 0, cpuShared: true };
    expect(placeable([need, need, need], c.nodes)).toBe(2);
    expect(placeable([{ ...need, cpu: 20 }], c.nodes)).toBe(1);
    expect(placeable([{ ...need, cpu: 20, cpuShared: false }], c.nodes)).toBe(0);
  });
  it('says it in words', () => {
    expect(footprintWords({ cpu: 0.55, memory: GIB, storage: 4 * GIB })).toBe('0.6 CPUs, 1.00 GiB memory, 4.00 GiB disk');
    expect(footprintWords({ cpu: 0, memory: 0, storage: 0 })).toBe('nothing');
  });
});
