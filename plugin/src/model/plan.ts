/*
 * The plan of a hosted cluster seen from above (DESIGN.md "The idea"), as
 * data: the wall by what separates it, breaches where nothing holds the
 * wall up, the gate by its API server, the court by its control plane, and
 * a cell per node along the wall. src/ui/Plan.tsx draws it.
 */

import { count, listWords, nodesOf } from './format';
import { clusterLevel, LEVEL_WORDS, networkWall } from './isolation';
import { titleOf } from './names';
import { clusterPhase, machinePhase, Tone, worst } from './phase';
import { condition, HostedCluster, IsolationLevel, NodePool, NodeProvider, PlatformStatus } from './types';

export interface PlanCell {
  key: string;
  tone: Tone;
  /** "demo-workers-x7k2p, ready". */
  title: string;
  pool: string;
  /** The machine it stands for; none for a node that is wanted and not there yet, or for several nodes. */
  machine?: string;
  /** Wanted, not there yet. */
  wanted?: boolean;
}

export interface Plan {
  level: IsolationLevel | null;
  /** Nothing holds the network wall up (null: not known). */
  breached: boolean | null;
  /** The API server answers. */
  open: boolean;
  court: Tone;
  etcd: { desired: number; ready: number };
  cells: PlanCell[];
  /** Nodes one cell stands for. */
  per: number;
  /** For people who do not see the drawing. */
  label: string;
}

/** More nodes than this are drawn several to a cell. */
export const MAX_CELLS = 60;

export interface PlanContext {
  providers: NodeProvider[];
  platform?: PlatformStatus;
}

/** Every node of the pools as a cell, in the pools' order: the machines, then the wanted ones. */
function cellsOf(c: HostedCluster, pools: NodePool[]): PlanCell[] {
  const out: PlanCell[] = [];
  for (const p of pools) {
    const pool = p.metadata.name;
    const machines = p.status?.machines ?? [];
    for (const m of machines) out.push({ key: `${pool}/${m.name}`, pool, machine: m.name, tone: machinePhase(m).tone, title: `${m.nodeName || m.name}, ${machinePhase(m).word.toLowerCase()}` });
    const missing = Math.max(0, (p.spec.replicas ?? p.spec.autoscaling?.min ?? 1) - machines.length);
    for (let i = 0; i < missing; i++) out.push({ key: `${pool}/+${i}`, pool, tone: 'idle', wanted: true, title: `A node of ${pool}, not there yet` });
  }
  // The pools cannot be read (a role), but the cluster counts its nodes.
  if (!pools.length && c.status?.nodes?.desired)
    for (let i = 0; i < c.status.nodes.desired; i++) {
      const ready = i < c.status.nodes.ready;
      out.push({ key: `node/${i}`, pool: '', tone: ready ? 'ok' : 'warn', title: ready ? 'A ready node' : 'A node that is not ready' });
    }
  return out;
}

/** Several nodes to a cell: the worst of them gives the colour, so a broken node never disappears. */
export function groupCells(cells: PlanCell[], max = MAX_CELLS): { cells: PlanCell[]; per: number } {
  if (cells.length <= max) return { cells, per: 1 };
  const pools = [...new Set(cells.map(c => c.pool))];
  let per = Math.ceil(cells.length / max);
  const size = (n: number) => pools.reduce((s, p) => s + Math.ceil(cells.filter(c => c.pool === p).length / n), 0);
  while (size(per) > max && per < cells.length) per++;
  const out: PlanCell[] = [];
  for (const pool of pools) {
    const of = cells.filter(c => c.pool === pool);
    for (let i = 0; i < of.length; i += per) {
      const part = of.slice(i, i + per);
      const bad = part.filter(c => c.tone === 'err' || c.tone === 'warn').length;
      out.push({ key: `${pool}/${i}`, pool, tone: worst(part.map(c => c.tone)), wanted: part.every(c => c.wanted), title: `${count(part.length, 'node')} of ${pool}${bad ? `, ${bad} not ready` : ''}` });
    }
  }
  return { cells: out, per };
}

/** The court's colour: the control plane's own state, whatever the nodes do. */
function courtTone(c: HostedCluster): Tone {
  const ph = clusterPhase(c).tone;
  if (c.status?.phase !== 'Ready' && (ph === 'idle' || ph === 'move')) return ph;
  const cp = condition(c, 'ControlPlaneReady')?.status;
  const etcd = condition(c, 'EtcdReady')?.status;
  if (cp === 'False' || etcd === 'False') return 'err';
  return cp === 'True' || c.status?.phase === 'Ready' ? 'ok' : ph;
}

export function planOf(c: HostedCluster, pools: NodePool[], ctx: PlanContext): Plan {
  const all = cellsOf(c, pools);
  const { cells, per } = groupCells(all);
  const level = clusterLevel(c, pools, ctx.providers);
  const wall = networkWall(c, ctx.platform);
  const open = condition(c, 'EndpointReady')?.status === 'True' || (!condition(c, 'EndpointReady') && c.status?.phase === 'Ready');
  const ready = all.filter(x => x.tone === 'ok').length;
  const cp = c.status?.controlPlane;
  const parts = [
    level ? `the wall is ${LEVEL_WORDS[level].toLowerCase()}` : 'no wall yet',
    wall === false ? 'open to the network of this cluster' : '',
    `its control plane has ${cp?.ready ?? 0} of ${cp?.desired ?? c.spec.controlPlane?.replicas ?? 1} replicas ready`,
    all.length ? `${nodesOf(ready, all.length)} ready` : 'no nodes',
    open ? 'the API server answers' : 'the API server does not answer yet',
  ].filter(Boolean);
  return {
    level,
    breached: wall === null ? null : !wall,
    open,
    court: courtTone(c),
    etcd: { desired: c.status?.etcd?.desired ?? c.spec.etcd?.replicas ?? 1, ready: c.status?.etcd?.ready ?? 0 },
    cells,
    per,
    label: `Plan of ${titleOf(c)}: ${listWords(parts)}.`,
  };
}

export interface Slot {
  /** Column and row of the cell in a side by side grid. */
  x: number;
  y: number;
}

/**
 * Places of n cells on the ring of a square grid, clockwise, the middle one
 * at the top middle, so the drawing is even. The bottom middle stays free:
 * it is the gate. `side`: cells on a side (odd, so that there is a middle).
 */
export function ring(n: number): { side: number; slots: Slot[] } {
  let side = 5;
  while (4 * (side - 1) - 1 < n) side += 2;
  const last = side - 1;
  const mid = last / 2;
  const path: Slot[] = [];
  for (let x = mid - 1; x >= 0; x--) path.push({ x, y: last });
  for (let y = last - 1; y >= 0; y--) path.push({ x: 0, y });
  for (let x = 1; x <= last; x++) path.push({ x, y: 0 });
  for (let y = 1; y <= last; y++) path.push({ x: last, y });
  for (let x = last - 1; x > mid; x--) path.push({ x, y: last });
  const from = Math.floor((path.length - n) / 2);
  return { side, slots: path.slice(from, from + n) };
}

/** The cells with an empty place between two pools, when the ring has room for it. */
export function spaced(cells: PlanCell[]): (PlanCell | null)[] {
  const out: (PlanCell | null)[] = [];
  cells.forEach((c, i) => {
    if (i && cells[i - 1].pool !== c.pool) out.push(null);
    out.push(c);
  });
  return out;
}
