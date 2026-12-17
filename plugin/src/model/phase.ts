/*
 * The phases of Cloister's objects as a tone and words for people. A tone
 * is never shown alone: the word goes with it (src/ui/Mark.tsx). A phase
 * a newer operator adds reads as it is written, not as an error.
 */

import { BootMedia, Condition, Host, HostedCluster, MachineStatus, NodePool, NodeProvider } from './types';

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
  Degraded: P('warn', 'Degraded'),
  Paused: P('idle', 'Paused'),
  Deleting: P('idle', 'Deleting'),
  Failed: P('err', 'Failed'),
};

export function clusterPhase(c: HostedCluster | null | undefined): PhaseWord {
  if (c?.metadata.deletionTimestamp) return CLUSTER.Deleting;
  return from(CLUSTER, c?.status?.phase, CLUSTER.Pending);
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
  return from(POOL, p?.status?.phase, POOL.Pending);
}

/** A machine from birth to death. A machine that runs but whose node is not ready needs a look. */
export function machinePhase(m: MachineStatus): PhaseWord {
  switch (m.phase) {
    case 'Running':
      return m.ready ? P('ok', 'Ready') : P('warn', 'Running, node not ready');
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

export const hostPhase = (h: Host | null | undefined): PhaseWord => from(HOST, h?.status?.phase, P('idle', 'Not seen yet'));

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

const ORDER: Tone[] = ['idle', 'ok', 'move', 'warn', 'err'];
/** The worst of several tones (idle when there is none). */
export const worst = (tones: Tone[]): Tone => tones.reduce<Tone>((a, b) => (ORDER.indexOf(b) > ORDER.indexOf(a) ? b : a), 'idle');
