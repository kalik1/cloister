/*
 * The phases of Cloister's objects as a tone and words for people. A tone
 * is never shown alone: the word goes with it (src/ui/Mark.tsx). A phase
 * a newer operator adds reads as it is written, not as an error.
 */

import { count, ms } from './format';
import { plain } from './plain';
import { ANNOTATIONS, BootMedia, Condition, Host, HostedCluster, MachineStatus, NodePool, NodeProvider } from './types';

/** ok: works; warn: needs a look; err: broken; move: something runs; idle: waiting, off, unknown. */
export type Tone = 'ok' | 'warn' | 'err' | 'move' | 'idle';

export interface PhaseWord {
  tone: Tone;
  word: string;
}

const P = (tone: Tone, word: string): PhaseWord => ({ tone, word });
const splitWords = (s: string) => s.replace(/([a-z])([A-Z])/g, (_m, a: string, b: string) => `${a} ${b.toLowerCase()}`);
const from = (table: Record<string, PhaseWord>, phase: string | undefined, none: PhaseWord): PhaseWord => (phase ? table[phase] ?? P('idle', splitWords(phase)) : none);

const CLUSTER: Record<string, PhaseWord> = {
  Pending: P('idle', 'Waiting to start'),
  Provisioning: P('move', 'Being built'),
  Ready: P('ok', 'Ready'),
  Upgrading: P('move', 'Upgrading'),
  Restoring: P('move', 'Going back to a snapshot'),
  Degraded: P('warn', 'Degraded'),
  Paused: P('idle', 'Paused'),
  Deleting: P('idle', 'Deleting'),
  Failed: P('err', 'Failed'),
};

/** "a node", "2 nodes": what a cluster that is ready still waits for; null when every wanted node is ready. */
export function awaitedNodes(c: HostedCluster | null | undefined): string | null {
  const n = c?.status?.nodes;
  if (c?.status?.phase !== 'Ready' || c.metadata.deletionTimestamp || !n || n.ready >= n.desired) return null;
  return n.desired - n.ready === 1 ? 'a node' : count(n.desired - n.ready, 'node');
}

/** A cluster answers without nodes, but can run nothing: while they come it is ready, and something still moves. */
export function clusterPhase(c: HostedCluster | null | undefined): PhaseWord {
  if (c?.metadata.deletionTimestamp) return CLUSTER.Deleting;
  const awaited = awaitedNodes(c);
  return awaited ? P('move', `Ready, waits for ${awaited}`) : from(CLUSTER, c?.status?.phase, CLUSTER.Pending);
}

const POOL: Record<string, PhaseWord> = {
  Pending: P('idle', 'Waiting to start'),
  Scaling: P('move', 'Scaling'),
  Updating: P('move', 'Replacing nodes'),
  Ready: P('ok', 'Ready'),
  Degraded: P('warn', 'Degraded'),
  Paused: P('idle', 'Paused'),
  Blocked: P('err', 'Blocked'),
  Deleting: P('idle', 'Deleting'),
};

export function poolPhase(p: NodePool | null | undefined): PhaseWord {
  if (p?.metadata.deletionTimestamp) return POOL.Deleting;
  return removesOnly(p) ? P('move', 'Removing nodes') : from(POOL, p?.status?.phase, POOL.Pending);
}

/** The operator says Updating too when a pool only gets smaller; nothing is replaced then. */
function removesOnly(p: NodePool | null | undefined): boolean {
  const all = p?.status?.machines ?? [];
  const going = all.filter(m => m.phase === 'Deleting' || m.phase === 'Deleted');
  return p?.status?.phase === 'Updating' && going.length > 0 && going.length < all.length && all.every(m => m.upToDate || going.includes(m)) && all.length - going.length >= (p.spec.replicas ?? 1);
}

/** What the pool says about itself, without the count of nodes that stands beside it already. */
export function poolSays(p: NodePool | null | undefined): string {
  const s = plain(p?.status?.message ?? '');
  const rest = s.replace(/^\d+ of \d+ nodes? (are|is) ready\.?\s*/, '');
  return (removesOnly(p) ? rest.replace(/^Replacing nodes: \d+ of \d+ (are|is) up to date\.?\s*/, '') : rest).trim();
}

/** A new node needs some minutes for its pod network: not ready is no fault before that. */
const NODE_STARTS = 5 * 60_000;
export const nodeStarts = (m: MachineStatus, now = Date.now()) => !m.ready && now - (ms(m.createdAt) ?? 0) < NODE_STARTS;

/** A machine from birth to death. A machine that has run for a while and whose node is not ready needs a look. */
export function machinePhase(m: MachineStatus, now = Date.now()): PhaseWord {
  switch (m.phase) {
    case 'Running':
      return m.ready ? P('ok', 'Ready') : nodeStarts(m, now) ? P('move', 'Starting') : P('warn', 'Running, node not ready');
    case 'Pending':
      return P('idle', 'Waiting to start');
    case 'Provisioning':
      return P('move', 'Being made');
    case 'Provisioned':
      return P('move', 'Joining the cluster');
    case 'Deleting':
    case 'Deleted':
      return P('idle', 'Being removed');
    case 'Failed':
      return P('err', 'Failed');
    case undefined:
    case '':
      return m.ready ? P('ok', 'Ready') : P('idle', 'Waiting to start');
    default:
      return P('idle', splitWords(m.phase));
  }
}

const HOST: Record<string, PhaseWord> = {
  Discovered: P('warn', 'Waits for approval'),
  Available: P('ok', 'Available'),
  Claimed: P('move', 'Claimed'),
  Installing: P('move', 'Installing'),
  Rebooting: P('move', 'Rebooting'),
  Joined: P('ok', 'Joined'),
  Releasing: P('warn', 'Must boot the media again'),
  Maintenance: P('idle', 'In maintenance'),
  Offline: P('warn', 'Offline'),
  Failed: P('err', 'Failed'),
};

/**
 * The cluster a released host still serves without a new approval, '' when it serves none before a person approves
 * it again, null for a host that never lost an approval. A host that ran a node loses its approval when it is
 * released (operator/internal/metal): nothing proves what the machine runs until it starts from the media again.
 */
export function releasedFrom(h: Host | null | undefined): string | null {
  if (!h || h.spec?.approved) return null;
  const kept = h.metadata.annotations?.[ANNOTATIONS.approvedFor];
  if (kept) return kept.split('/').pop() ?? kept;
  return h.status?.conditions?.some(c => c.type === 'Clean' && c.status === 'False') ? '' : null;
}

export function hostPhase(h: Host | null | undefined): PhaseWord {
  const old = releasedFrom(h);
  if (old !== null && h?.status?.phase === 'Discovered') return P('warn', 'Waits for approval again');
  if (old && h?.status?.phase === 'Available') return P('ok', `Available for ${old} only`);
  return from(HOST, h?.status?.phase, P('idle', 'Not seen yet'));
}

const MEDIA: Record<string, PhaseWord> = {
  Preparing: P('move', 'Preparing'),
  Ready: P('ok', 'Ready'),
  Expired: P('idle', 'Expired'),
  Revoked: P('idle', 'Revoked'),
  Failed: P('err', 'Failed'),
};

export const mediaPhase = (m: BootMedia | null | undefined): PhaseWord => from(MEDIA, m?.status?.phase, MEDIA.Preparing);

export function providerPhase(p: NodeProvider): PhaseWord {
  if (p.spec.enabled === false) return P('idle', 'Off');
  if (!p.status) return P('idle', 'Not checked yet');
  if (p.status.ready) return P('ok', 'Ready');
  return P('warn', p.status.missing?.length ? 'Something is missing' : 'Not ready');
}

/** A condition's state as a tone: False is a warning, Unknown is waiting. */
export const conditionTone = (c: Condition | undefined): Tone => (!c ? 'idle' : c.status === 'True' ? 'ok' : c.status === 'False' ? 'warn' : 'idle');

/** A host on its way to a cluster has not joined yet, and its disk holds a node on purpose: neither is a fault. */
export function hostConditionTone(h: Host, c: Condition): Tone {
  if (c.status !== 'False') return conditionTone(c);
  if (c.type === 'Clean' && h.status?.claimedBy) return 'idle';
  return hostPhase(h).tone === 'move' ? 'move' : 'warn';
}

/** A pool that scales or replaces nodes is not ready yet, by its own work. */
export const poolConditionTone = (p: NodePool, c: Condition): Tone => (c.status === 'False' && poolPhase(p).tone === 'move' ? 'move' : conditionTone(c));

const ORDER: Tone[] = ['idle', 'ok', 'move', 'warn', 'err'];
/** The worst of several tones (idle when there is none). */
export const worst = (tones: Tone[]): Tone => tones.reduce<Tone>((a, b) => (ORDER.indexOf(b) > ORDER.indexOf(a) ? b : a), 'idle');
