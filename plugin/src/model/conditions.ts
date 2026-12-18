/*
 * The conditions of a HostedCluster, in the order things happen, each with
 * what it means and where to look when it is not met.
 */

import { ms } from './format';
import { clusterPhase, Tone } from './phase';
import { plain } from './plain';
import { Condition, HostedCluster } from './types';

export interface ConditionText {
  type: string;
  title: string;
  /** What it means when it holds. */
  means: string;
  /** What to look at when it does not. */
  look: string;
  /** The tab of the cluster's page that says more. */
  tab?: string;
}

export const CLUSTER_CONDITIONS: ConditionText[] = [
  { type: 'EngineReady', title: 'Engine', means: 'The parts Cloister builds clusters with (Cluster API, Kamaji, cert-manager) are running.', look: "Open Settings, Engine: a part that is missing stops every cluster's changes, not what runs." },
  { type: 'VersionSupported', title: 'Version', means: 'Cloister can run this Kubernetes version, and the nodes are not too old for it.', look: 'Upgrade the control plane or the pools named here.' },
  { type: 'NamespaceReady', title: 'Namespaces', means: 'Its two namespaces exist, with their limits and network policies.', look: 'A namespace of the same name that belongs to something else is the usual reason.' },
  { type: 'EtcdReady', title: 'etcd', means: 'Its own database answers. It holds every object of the hosted cluster.', look: 'See its members, volumes and logs.', tab: 'control-plane' },
  { type: 'ControlPlaneReady', title: 'Control plane', means: 'The API server, controller manager and scheduler run.', look: 'See the pods and their logs.', tab: 'control-plane' },
  { type: 'EndpointReady', title: 'Address', means: 'The API server answers at its address.', look: 'See how it is reached, and whether the address is free.', tab: 'networking' },
  { type: 'AddonsReady', title: 'Add-ons', means: 'The pod network and the other parts Cloister installs inside are running.', look: 'See what runs inside.', tab: 'workloads' },
  { type: 'NodesReady', title: 'Nodes', means: 'Every node the pools ask for is ready.', look: 'See which machine is not, and why.', tab: 'nodes' },
  { type: 'Isolated', title: 'Isolation', means: 'What separates it from this cluster is in place and enforced.', look: 'The isolation panel says what is missing.' },
  { type: 'BackupReady', title: 'etcd snapshots', means: 'Snapshots run as planned and the last one worked.', look: 'See the last runs.', tab: 'backups' },
  { type: 'Ready', title: 'Ready', means: 'The cluster can be used.', look: 'The conditions above say what is missing.' },
];

const TEXT = new Map(CLUSTER_CONDITIONS.map(c => [c.type, c]));

export interface ConditionRow extends ConditionText {
  condition?: Condition;
  tone: Tone;
  state: string;
  /** What the operator says about it, or what its being off means. */
  says?: string;
}

/** These are faults whatever else goes on; the others are "not yet" while the cluster is being built or waits for its nodes. */
const ALWAYS_A_FAULT = new Set(['Isolated', 'VersionSupported', 'BackupReady']);
/** Add-ons start when the first node is ready, which takes them a few minutes. */
const ADDONS_START = 10 * 60_000;

/** Every known condition in order, then those a newer operator adds. Snapshots that are off are a choice, not a fault. */
export function conditionRows(c: HostedCluster, now: number): ConditionRow[] {
  const got = c.status?.conditions ?? [];
  const moves = clusterPhase(c).tone === 'move';
  const row = (text: ConditionText, cond?: Condition): ConditionRow => {
    const r = { ...text, condition: cond, says: plain(cond?.message) };
    if (!cond) return { ...r, tone: 'idle', state: 'Not reported yet' };
    if (cond.status === 'True') return { ...r, tone: 'ok', state: 'Yes' };
    if (cond.status !== 'False') return { ...r, tone: 'move', state: 'Being checked' };
    if (text.type === 'BackupReady' && !c.spec.etcd?.snapshots?.enabled && cond.reason === 'TurnedOff') return { ...r, tone: 'idle', state: 'Off', says: 'Off, as its settings say: no copies are taken on their own.' };
    if (text.type === 'Isolated' && cond.reason === 'OtherNetwork') return { ...r, tone: 'warn', state: 'In part' };
    const starts = text.type === 'AddonsReady' && now - (ms(cond.lastTransitionTime) ?? 0) < ADDONS_START;
    return (moves || starts) && !ALWAYS_A_FAULT.has(text.type) ? { ...r, tone: 'move', state: 'Not yet' } : { ...r, tone: 'warn', state: 'No' };
  };
  const known = CLUSTER_CONDITIONS.filter(t => t.type !== 'BackupReady' || c.spec.etcd?.snapshots?.enabled || got.some(x => x.type === t.type)).map(t => row(t, got.find(x => x.type === t.type)));
  const more = got.filter(x => !TEXT.has(x.type)).map(x => row({ type: x.type, title: x.type.replace(/([a-z])([A-Z])/g, '$1 $2'), means: x.message || '', look: '' }, x));
  return [...known, ...more];
}
