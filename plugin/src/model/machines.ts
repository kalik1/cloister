/*
 * A node from birth to death: the steps between "a pool asks for it" and
 * "it is gone", from what the pool reports (NodePool.status.machines) and
 * the live node of the hosted cluster when the gateway gives it.
 */

import { parseQuantity } from './format';
import { machinePhase, nodeStarts, Tone } from './phase';
import { plain } from './plain';
import { MachineStatus, Obj } from './types';

export interface LifeStep {
  id: 'asked' | 'made' | 'joined' | 'ready' | 'leaving';
  title: string;
  state: 'done' | 'now' | 'todo' | 'failed';
  text: string;
}

const MADE_BY: Record<string, string> = { VirtualMachine: 'Its virtual machine exists.', Pod: 'Its pod exists.', Host: 'A host was chosen for it and installed.' };

export function lifeSteps(m: MachineStatus, now = Date.now()): LifeStep[] {
  const kind = m.workload?.split('/')[0] ?? '';
  const failed = m.phase === 'Failed';
  const leaving = m.phase === 'Deleting' || m.phase === 'Deleted';
  const made = !!m.workload && m.phase !== 'Pending' && m.phase !== 'Provisioning';
  const joined = !!m.nodeName;
  const reached = [true, made || joined || m.ready, joined || m.ready, m.ready];
  const at = reached.lastIndexOf(true) + 1;
  const state = (i: number): LifeStep['state'] => (leaving ? (reached[i] ? 'done' : 'todo') : reached[i] ? 'done' : i === at ? (failed ? 'failed' : 'now') : 'todo');
  const why = m.message ? ` ${plain(m.message)}${/[.!?]$/.test(m.message) ? '' : '.'}` : '';
  const steps: LifeStep[] = [
    { id: 'asked', title: 'Asked for', state: 'done', text: 'Its pool wants one more node.' },
    { id: 'made', title: 'Made', state: state(1), text: reached[1] ? MADE_BY[kind] ?? 'Its machine exists.' : `The machine is being made.${why}` },
    { id: 'joined', title: 'Joined', state: state(2), text: reached[2] ? `It is the node ${m.nodeName || m.name} of the hosted cluster.` : `It starts, gets its keys and joins.${reached[1] ? why : ''}` },
    { id: 'ready', title: 'Ready', state: joined && !m.ready && !failed && !leaving && !nodeStarts(m, now) ? 'failed' : state(3), text: m.ready ? 'It runs workloads.' : joined ? `The node is there but not ready.${why}` : 'Its pod network starts and it can run workloads.' },
  ];
  if (leaving) steps.push({ id: 'leaving', title: 'Leaving', state: 'now', text: `Its pods are moved away, then the machine is removed.${why}` });
  return steps;
}

export interface LiveNode {
  ready: boolean;
  unschedulable: boolean;
  /** Pressure and other conditions that are not as they should be. */
  troubles: string[];
  version: string;
  os: string;
  runtime: string;
  addresses: string[];
  cpu: number;
  memory: number;
  pods: number;
}

const TROUBLE: Record<string, string> = { MemoryPressure: 'It runs out of memory', DiskPressure: 'It runs out of disk', PIDPressure: 'It runs out of process ids', NetworkUnavailable: 'Its network is not set up' };

/** What the hosted cluster says about a node. */
export function liveNode(n: Obj): LiveNode {
  const s = n.status ?? {};
  const conds = (s.conditions ?? []) as any[];
  const info = s.nodeInfo ?? {};
  return {
    ready: conds.some(c => c.type === 'Ready' && c.status === 'True'),
    unschedulable: !!n.spec?.unschedulable,
    troubles: conds.filter(c => TROUBLE[c.type] && c.status === 'True').map(c => TROUBLE[c.type]),
    version: info.kubeletVersion ?? '',
    os: [info.osImage, info.kernelVersion && `kernel ${info.kernelVersion}`].filter(Boolean).join(', '),
    runtime: info.containerRuntimeVersion ?? '',
    addresses: (s.addresses ?? []).filter((a: any) => a.type === 'InternalIP' || a.type === 'ExternalIP').map((a: any) => a.address),
    cpu: parseQuantity(s.allocatable?.cpu ?? s.capacity?.cpu) ?? 0,
    memory: parseQuantity(s.allocatable?.memory ?? s.capacity?.memory) ?? 0,
    pods: parseQuantity(s.allocatable?.pods) ?? 0,
  };
}

/** One tone and word for a machine, with the live node's own troubles. */
export function machineWord(m: MachineStatus, node?: Obj): { tone: Tone; word: string } {
  const ph = machinePhase(m);
  if (ph.tone !== 'ok') return ph;
  if (!m.upToDate) return { tone: 'move', word: 'Ready, will be replaced' };
  if (!node) return ph;
  const live = liveNode(node);
  if (live.troubles.length) return { tone: 'warn', word: live.troubles[0] };
  if (live.unschedulable) return { tone: 'idle', word: 'Ready, takes no new pods' };
  return ph;
}
