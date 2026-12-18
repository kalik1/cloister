/*
 * The creation of a hosted cluster as steps a person can follow, read
 * from its conditions and its pools' machines. A step is done when its
 * condition is True; the first one that is not is the one that runs, and
 * its message says what it waits for.
 */

import { ms, nodesOf } from './format';
import { plain } from './plain';
import { Condition, condition, HostedCluster, NodePool } from './types';

export type StepState = 'done' | 'running' | 'waiting' | 'problem';

export interface CreationStep {
  id: string;
  title: string;
  /** What it makes, in plain words. */
  text: string;
  state: StepState;
  /** What the operator says about it now. */
  message?: string;
  /** When it was done (ms). */
  at?: number | null;
}

export interface Creation {
  steps: CreationStep[];
  done: number;
  /** Everything is ready, nodes too. */
  ready: boolean;
  /** The API answers: a kubeconfig is of use already. */
  usable: boolean;
  /** Minutes without any progress, when it looks stuck. */
  quietMinutes: number | null;
}

const PARTS: { type: string; title: string; text: string }[] = [
  { type: 'EngineReady', title: 'Engine', text: 'Cluster API and Kamaji run in this cluster' },
  { type: 'NamespaceReady', title: 'Namespaces', text: 'One for the keys, one for the nodes, with their network rules and quota' },
  { type: 'EtcdReady', title: 'etcd', text: 'The database of the new cluster, its own' },
  { type: 'EndpointReady', title: 'Address', text: 'Where the new API server answers' },
  { type: 'ControlPlaneReady', title: 'Control plane', text: 'Certificates, API server, controller manager and scheduler' },
];

const isDone = (c: Condition | undefined) => c?.status === 'True';

function poolStep(p: NodePool): CreationStep {
  const want = p.spec.replicas ?? 1;
  const ready = p.status?.readyReplicas ?? 0;
  const busy = (p.status?.machines ?? []).find(m => !m.ready);
  const blocked = p.status?.phase === 'Blocked';
  const done = !!p.status && ready >= want && (p.status.phase === 'Ready' || want === 0);
  return {
    id: `pool/${p.metadata.name}`,
    title: `Nodes: ${p.metadata.name}`,
    text: want ? `${nodesOf(ready, want)} ready` : 'No nodes wanted',
    state: done ? 'done' : blocked ? 'problem' : 'waiting',
    message: done ? undefined : plain(blocked ? p.status?.message : busy?.message || p.status?.message) || undefined,
  };
}

/** The last time anything moved (ms): conditions, machines, the creation itself. */
function lastMove(c: HostedCluster, pools: NodePool[]): number {
  const times = [c.metadata.creationTimestamp, ...(c.status?.conditions ?? []).map(x => x.lastTransitionTime), ...pools.flatMap(p => [...(p.status?.conditions ?? []).map(x => x.lastTransitionTime), ...(p.status?.machines ?? []).map(m => m.createdAt)])];
  return Math.max(0, ...times.map(t => ms(t) ?? 0));
}

export function creationOf(c: HostedCluster, pools: NodePool[], now: number): Creation {
  const of = (type: string) => condition(c, type);
  const steps: CreationStep[] = PARTS.map(p => {
    const x = of(p.type);
    return { id: p.type, title: p.title, text: p.text, state: isDone(x) ? 'done' : 'waiting', message: isDone(x) ? undefined : x?.message, at: isDone(x) ? ms(x?.lastTransitionTime) : null };
  });
  const nodes = [...pools].sort((a, b) => a.metadata.name.localeCompare(b.metadata.name)).map(poolStep);
  const addons = of('AddonsReady');
  steps.push(...nodes, {
    id: 'AddonsReady',
    title: 'Add-ons',
    text: 'The network of the pods, DNS, metrics',
    state: isDone(addons) ? 'done' : 'waiting',
    message: isDone(addons) ? undefined : addons?.message ?? c.status?.addons?.find(a => !a.ready)?.message,
    at: isDone(addons) ? ms(addons?.lastTransitionTime) : null,
  });
  // The API answers before its later parts are done: what comes first in the list may still be reported late.
  const failed = c.status?.phase === 'Failed';
  let current = true;
  for (const s of steps) {
    if (s.state !== 'waiting' || !current) continue;
    s.state = failed ? 'problem' : 'running';
    if (failed) s.message = s.message || c.status?.message;
    // Nodes and add-ons come together: a pod network needs a node, a node is ready with its network.
    if (!s.id.startsWith('pool/')) current = false;
  }
  const done = steps.filter(s => s.state === 'done').length;
  const usable = isDone(of('ControlPlaneReady')) && isDone(of('EndpointReady'));
  const ready = done === steps.length || (c.status?.phase === 'Ready' && nodes.every(n => n.state === 'done'));
  const quiet = (now - lastMove(c, pools)) / 60_000;
  return { steps, done, ready, usable, quietMinutes: !ready && quiet >= 10 ? Math.floor(quiet) : null };
}
