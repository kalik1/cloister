/*
 * What a new cluster takes from this one, against what is free. The
 * control plane and etcd numbers are the requests Cloister sets when the
 * spec leaves them empty. A virtual machine reserves its memory; its CPUs
 * are shared with the others unless they are dedicated.
 */

import { bytes, parseQuantity } from './format';
import { quantity, withDefaults } from './schemaForm';
import { ComponentSpec, HostedClusterSpec, NodePool, NodeProvider, Obj } from './types';

export interface Footprint {
  /** CPUs. */
  cpu: number;
  /** Bytes. */
  memory: number;
  /** Bytes of persistent volumes. */
  storage: number;
}

export const NOTHING: Footprint = { cpu: 0, memory: 0, storage: 0 };
const GIB = 2 ** 30;
const MIB = 2 ** 20;

export const add = (a: Footprint, b: Footprint): Footprint => ({ cpu: a.cpu + b.cpu, memory: a.memory + b.memory, storage: a.storage + b.storage });
export const times = (a: Footprint, n: number): Footprint => ({ cpu: a.cpu * n, memory: a.memory * n, storage: a.storage * n });

/** Cloister's requests for one replica of each part (operator/internal/core). */
const DEFAULT_REQUESTS = {
  apiServer: { cpu: 0.25, memory: 512 * MIB },
  controllerManager: { cpu: 0.1, memory: 128 * MIB },
  scheduler: { cpu: 0.05, memory: 64 * MIB },
  konnectivity: { cpu: 0.05, memory: 64 * MIB },
  etcd: { cpu: 0.1, memory: 256 * MIB },
};

function requested(c: Pick<ComponentSpec, 'resources'> | undefined, fallback: { cpu: number; memory: number }): Footprint {
  // Kubernetes takes a limit as the request when only the limit is set.
  const of = (k: 'cpu' | 'memory') => quantity(c?.resources?.requests?.[k]) ?? quantity(c?.resources?.limits?.[k]) ?? fallback[k];
  return { cpu: of('cpu'), memory: of('memory'), storage: 0 };
}

export function controlPlaneFootprint(s: HostedClusterSpec): Footprint {
  const cp = s.controlPlane ?? {};
  const replica = [requested(cp.apiServer, DEFAULT_REQUESTS.apiServer), requested(cp.controllerManager, DEFAULT_REQUESTS.controllerManager), requested(cp.scheduler, DEFAULT_REQUESTS.scheduler), { ...DEFAULT_REQUESTS.konnectivity, storage: 0 }].reduce(add, NOTHING);
  const member = { ...requested(s.etcd, DEFAULT_REQUESTS.etcd), storage: quantity(s.etcd?.size) ?? 4 * GIB };
  const snapshots = s.etcd?.snapshots?.enabled ? quantity(s.etcd.snapshots.size) ?? 5 * GIB : 0;
  return add(add(times(replica, cp.replicas ?? 1), times(member, s.etcd?.replicas ?? 1)), { ...NOTHING, storage: snapshots });
}

export interface NodeNeeds extends Footprint {
  /** The CPUs are shared with other machines of this cluster. */
  cpuShared: boolean;
}

/** What one node of a pool takes here; null when it takes nothing here (a physical machine, a cloud). */
export function nodeNeeds(provider: NodeProvider | undefined, parameters: Record<string, unknown> | undefined): NodeNeeds | null {
  const driver = provider?.spec.type === 'BuiltIn' ? provider.spec.driver : undefined;
  if (driver !== 'vm' && driver !== 'pod') return null;
  const p = (withDefaults(provider?.spec.parametersSchema, parameters ?? {}) ?? {}) as Record<string, unknown>;
  const disk = quantity(p.diskSize) ?? 20 * GIB;
  if (driver === 'vm') return { cpu: quantity(p.cores) ?? 2, memory: quantity(p.memory) ?? 4 * GIB, storage: disk, cpuShared: p.dedicatedCPU !== true };
  // A node pod keeps its disk on the node itself unless it has a storage class.
  return { cpu: quantity(p.cpu) ?? 2, memory: quantity(p.memory) ?? 4 * GIB, storage: p.storageClassName ? disk : 0, cpuShared: false };
}

/** The most nodes a pool may have: what the autoscaler may ask for, else the wanted number. */
export const mostNodes = (p: NodePool) => p.spec.autoscaling?.max ?? p.spec.replicas ?? 1;

export interface FreeNode extends Footprint {
  name: string;
}

export interface Capacity {
  nodes: FreeNode[];
  free: Footprint;
  total: Footprint;
}

const podRequests = (pod: Obj): Footprint => {
  const of = (c: any): Footprint => ({ cpu: parseQuantity(c.resources?.requests?.cpu) ?? 0, memory: parseQuantity(c.resources?.requests?.memory) ?? 0, storage: 0 });
  const main = (pod.spec?.containers ?? []).map(of).reduce(add, NOTHING);
  const init = (pod.spec?.initContainers ?? []).map(of) as Footprint[];
  // A pod reserves the larger of its containers together and its largest init container.
  return { cpu: Math.max(main.cpu, ...init.map(x => x.cpu)), memory: Math.max(main.memory, ...init.map(x => x.memory)), storage: 0 };
};

/** What each schedulable node of this cluster has left after the requests of its pods. */
export function capacityOf(nodes: Obj[], pods: Obj[]): Capacity {
  const used = new Map<string, Footprint>();
  for (const p of pods) {
    const n = p.spec?.nodeName;
    if (!n || p.status?.phase === 'Succeeded' || p.status?.phase === 'Failed') continue;
    used.set(n, add(used.get(n) ?? NOTHING, podRequests(p)));
  }
  const list = nodes
    .filter(n => !n.spec?.unschedulable && !(n.spec?.taints ?? []).some((t: any) => t.effect === 'NoSchedule' || t.effect === 'NoExecute'))
    .map(n => {
      const all: Footprint = { cpu: parseQuantity(n.status?.allocatable?.cpu) ?? 0, memory: parseQuantity(n.status?.allocatable?.memory) ?? 0, storage: 0 };
      const u = used.get(n.metadata.name) ?? NOTHING;
      return { name: n.metadata.name, all, cpu: Math.max(0, all.cpu - u.cpu), memory: Math.max(0, all.memory - u.memory), storage: 0 };
    });
  return {
    nodes: list.map(({ name, cpu, memory, storage }) => ({ name, cpu, memory, storage })),
    free: list.reduce<Footprint>((a, b) => add(a, b), NOTHING),
    total: list.reduce<Footprint>((a, b) => add(a, b.all), NOTHING),
  };
}

/** How many of `needs` find a node with room, the largest placed first. */
export function placeable(needs: NodeNeeds[], nodes: FreeNode[]): number {
  const left = nodes.map(n => ({ cpu: n.cpu, memory: n.memory }));
  let placed = 0;
  for (const x of [...needs].sort((a, b) => b.memory - a.memory || b.cpu - a.cpu)) {
    const cpu = x.cpuShared ? 0 : x.cpu;
    const home = left.filter(n => n.memory >= x.memory && n.cpu >= cpu).sort((a, b) => b.memory - a.memory)[0];
    if (!home) continue;
    home.memory -= x.memory;
    home.cpu -= cpu;
    placed++;
  }
  return placed;
}

const round = (n: number) => (Math.round(n * 10) / 10).toString();
/** "4 CPUs, 8 GiB memory, 40 GiB disk". */
export function footprintWords(f: Footprint): string {
  return [f.cpu ? `${round(f.cpu)} CPU${f.cpu === 1 ? '' : 's'}` : '', f.memory ? `${bytes(f.memory)} memory` : '', f.storage ? `${bytes(f.storage)} disk` : ''].filter(Boolean).join(', ') || 'nothing';
}
