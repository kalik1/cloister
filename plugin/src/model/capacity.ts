/*
 * What hosted clusters take here: the CPU and memory their pods reserve
 * (requests), control planes apart from nodes, against what this cluster
 * has to give. Reserved is what decides whether one more pod fits; use is
 * another number. Physical machines take nothing here.
 */

import { parseQuantity } from './format';
import { LABELS, Obj } from './types';

export interface Amount {
  /** Cores. */
  cpu: number;
  /** Bytes. */
  memory: number;
}

export const ZERO: Amount = { cpu: 0, memory: 0 };
export const plus = (a: Amount, b: Amount): Amount => ({ cpu: a.cpu + b.cpu, memory: a.memory + b.memory });

const amount = (r: { cpu?: string | number; memory?: string | number } | undefined): Amount => ({ cpu: parseQuantity(r?.cpu) ?? 0, memory: parseQuantity(r?.memory) ?? 0 });

/** What a pod reserves: its containers together (sidecars too), or its largest init container, plus the overhead of its runtime. */
export function podRequests(p: Obj): Amount {
  const main = (p.spec?.containers ?? []).map((c: any) => amount(c.resources?.requests ?? c.resources?.limits)).reduce(plus, ZERO);
  const inits = (p.spec?.initContainers ?? []) as any[];
  const sidecars = inits.filter(c => c.restartPolicy === 'Always').map(c => amount(c.resources?.requests)).reduce(plus, ZERO);
  const init = inits.filter(c => c.restartPolicy !== 'Always').map(c => amount(c.resources?.requests)).reduce((a, b) => ({ cpu: Math.max(a.cpu, b.cpu), memory: Math.max(a.memory, b.memory) }), ZERO);
  const run = plus(main, sidecars);
  return plus({ cpu: Math.max(run.cpu, init.cpu), memory: Math.max(run.memory, init.memory) }, amount(p.spec?.overhead));
}

/** A pod that still holds its share of a node. */
const holds = (p: Obj) => p.status?.phase !== 'Succeeded' && p.status?.phase !== 'Failed';

export interface Share {
  cluster: string;
  controlPlane: Amount;
  nodes: Amount;
  total: Amount;
}

/** What each hosted cluster reserves, by its pods' labels, the largest first. */
export function shares(pods: Obj[]): Share[] {
  const by = new Map<string, Share>();
  for (const p of pods) {
    const cluster = p.metadata.labels?.[LABELS.cluster];
    if (!cluster || !holds(p)) continue;
    const s = by.get(cluster) ?? { cluster, controlPlane: ZERO, nodes: ZERO, total: ZERO };
    const a = podRequests(p);
    const inNodes = p.metadata.namespace?.endsWith('-nodes');
    by.set(cluster, { ...s, [inNodes ? 'nodes' : 'controlPlane']: plus(inNodes ? s.nodes : s.controlPlane, a), total: plus(s.total, a) });
  }
  return [...by.values()].sort((a, b) => b.total.memory - a.total.memory || a.cluster.localeCompare(b.cluster));
}

/** What the nodes of this cluster have to give to pods; cordoned nodes count, they still hold what runs. */
export const allocatable = (nodes: Obj[]): Amount => nodes.map(n => amount(n.status?.allocatable ?? n.status?.capacity)).reduce(plus, ZERO);

/** Cores for people: "250 m" reads badly, "0.25" and "12" do not. */
export function cores(n: number): string {
  if (n === 0) return '0';
  if (n < 0.01) return 'under 0.01';
  return n >= 10 ? String(Math.round(n)) : String(Math.round(n * 100) / 100);
}
