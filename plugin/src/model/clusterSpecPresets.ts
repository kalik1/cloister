/*
 * The sizes of the new-cluster flow. A preset is only a set of answers to
 * the full form: control plane and etcd replicas, snapshots, protection,
 * and how many nodes of what size. Where nodes run decides how a size is
 * written (cores and memory of a VM, CPU and memory of a pod); physical
 * machines and clouds have their own sizes, so only the count is set.
 */

import { HostedClusterSpec, NodePoolSpec, NodeProvider } from './types';

export type PresetId = 'try' | 'team' | 'production';

export interface Preset {
  id: PresetId;
  title: string;
  /** Who it is for, in one sentence. */
  summary: string;
  facts: string[];
  nodes: number;
  node: { cpu: number; memory: string; disk: string };
  cluster: Pick<HostedClusterSpec, 'controlPlane' | 'etcd' | 'deletionProtection'>;
}

export const PRESETS: Preset[] = [
  {
    id: 'try',
    title: 'Try it',
    summary: 'A small cluster for tests and demos. It costs little and is quick to make and to delete.',
    facts: ['1 control plane replica and 1 etcd member: a restart of either is a short pause of the API', '1 node', 'No snapshots'],
    nodes: 1,
    node: { cpu: 2, memory: '4Gi', disk: '20Gi' },
    cluster: { controlPlane: { replicas: 1 }, etcd: { replicas: 1, size: '4Gi' } },
  },
  {
    id: 'team',
    title: 'Team',
    summary: 'A cluster people work on every day. It survives the loss of a node and keeps snapshots.',
    facts: ['2 control plane replicas and 3 etcd members', '3 nodes', 'An etcd snapshot every 6 hours, 8 kept', 'It cannot be deleted by mistake'],
    nodes: 3,
    node: { cpu: 4, memory: '8Gi', disk: '40Gi' },
    cluster: { controlPlane: { replicas: 2 }, etcd: { replicas: 3, size: '8Gi', snapshots: { enabled: true, schedule: '0 */6 * * *', keep: 8, size: '5Gi' } }, deletionProtection: true },
  },
  {
    id: 'production',
    title: 'Production',
    summary: 'Room for real load, more history to go back to.',
    facts: ['3 control plane replicas and 3 etcd members', '3 larger nodes', 'An etcd snapshot every hour, 48 kept', 'It cannot be deleted by mistake'],
    nodes: 3,
    node: { cpu: 8, memory: '16Gi', disk: '80Gi' },
    cluster: { controlPlane: { replicas: 3 }, etcd: { replicas: 3, size: '16Gi', snapshots: { enabled: true, schedule: '0 * * * *', keep: 48, size: '20Gi' } }, deletionProtection: true },
  },
];

/** A preset's node size in the words of the provider's parameters; {} when the provider sizes its own machines. */
export function presetParameters(p: Preset, provider: NodeProvider | undefined): Record<string, unknown> {
  if (provider?.spec.type !== 'BuiltIn') return {};
  const all: Record<string, unknown> =
    provider.spec.driver === 'vm'
      ? { cores: p.node.cpu, memory: p.node.memory, diskSize: p.node.disk }
      : provider.spec.driver === 'pod'
      ? { cpu: String(p.node.cpu), memory: p.node.memory, diskSize: p.node.disk }
      : {};
  // A schema that lacks one of them refuses it: an engine of another version may have other settings.
  const known = provider.spec.parametersSchema?.properties;
  return known ? Object.fromEntries(Object.entries(all).filter(([k]) => k in known)) : all;
}

/** A copy without some of its fields. */
export function without<T extends object, K extends keyof T>(o: T | undefined, ...keys: K[]): Omit<T, K> {
  return Object.fromEntries(Object.entries(o ?? {}).filter(([k]) => !keys.includes(k as K))) as Omit<T, K>;
}

/** The cluster's fields of a preset laid over a spec: what the preset does not name stays. */
export function withPreset(spec: HostedClusterSpec, p: Preset): HostedClusterSpec {
  const rest = without(spec, 'deletionProtection');
  const snapshots = p.cluster.etcd?.snapshots;
  return {
    ...rest,
    controlPlane: { ...rest.controlPlane, ...p.cluster.controlPlane },
    etcd: { ...without(rest.etcd, 'snapshots'), ...p.cluster.etcd, ...(snapshots ? { snapshots: { ...spec.etcd?.snapshots, ...snapshots } } : {}) },
    ...(p.cluster.deletionProtection ? { deletionProtection: true } : {}),
  };
}

/** A preset's pool fields laid over a pool's spec; the parameters of another provider do not survive. */
export function poolWithPreset(spec: NodePoolSpec, p: Preset, provider: NodeProvider | undefined): NodePoolSpec {
  const own = provider && provider.metadata.name === spec.provider ? spec.parameters : undefined;
  const parameters = { ...own, ...presetParameters(p, provider) };
  return { ...spec, replicas: p.nodes, ...(Object.keys(parameters).length ? { parameters } : { parameters: undefined }) };
}
