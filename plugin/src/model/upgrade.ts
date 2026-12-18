/*
 * An upgrade of a hosted cluster, prepared: what stands in the way, what
 * happens in which order, and the objects it writes. The pools that follow
 * the control plane come after it on their own; a person who wants them
 * later keeps them at their version first, in the same change.
 */

import { count, listWords, ms, spanWords } from './format';
import { titleOf } from './names';
import { poolPhase } from './phase';
import { HostedCluster, NodePool } from './types';
import { currentVersion, minorOf, poolSkews, UpgradeTarget } from './version';

export interface UpgradeCheck {
  id: string;
  tone: 'ok' | 'warn' | 'err';
  text: string;
  /** The tab that repairs it. */
  tab?: string;
}

const DAY = 86_400_000;

/** What to know before the upgrade. "err" stops it. */
export function upgradeChecks(c: HostedCluster, pools: NodePool[], target: UpgradeTarget, now: number): UpgradeCheck[] {
  const out: UpgradeCheck[] = [];
  const phase = c.status?.phase;
  if (phase === 'Ready') out.push({ id: 'state', tone: 'ok', text: 'The control plane is ready.' });
  else out.push({ id: 'state', tone: phase === 'Degraded' ? 'warn' : 'err', text: phase === 'Degraded' ? `The cluster is degraded: ${c.status?.message ?? 'see its summary'} Better repair it first.` : 'Wait until the cluster is ready.', tab: 'summary' });
  const old = poolSkews(pools, c, target.version).filter(s => s.blocks);
  if (old.length) out.push({ id: 'skew', tone: 'err', text: `${old.length === 1 ? 'Pool' : 'Pools'} ${listWords(old.map(s => s.pool.metadata.name))} would be too old for ${target.version}. Upgrade ${old.length === 1 ? 'it' : 'them'} first.`, tab: 'nodes' });
  else if (pools.length) out.push({ id: 'skew', tone: 'ok', text: `The nodes can work with ${target.version}.` });
  const busy = pools.filter(p => poolPhase(p).tone === 'move');
  if (busy.length) out.push({ id: 'busy', tone: 'warn', text: `${listWords(busy.map(p => p.metadata.name))} ${busy.length === 1 ? 'is' : 'are'} changing now. Let ${busy.length === 1 ? 'it' : 'them'} finish first: an upgrade does not wait, and replaces the same nodes again.`, tab: 'nodes' });
  const last = c.status?.etcd?.lastSnapshot;
  const at = last?.result === 'Succeeded' ? ms(last.time) : null;
  if (at !== null && now - at < DAY) out.push({ id: 'snapshot', tone: 'ok', text: `The last etcd snapshot is ${spanWords(now - at)} old.` });
  else out.push({ id: 'snapshot', tone: 'warn', text: `${at !== null ? `The last etcd snapshot is ${spanWords(now - at)} old.` : 'There is no etcd snapshot.'} An upgrade cannot be undone: take one first.`, tab: 'backups' });
  if (target.kind === 'minor') out.push({ id: 'apis', tone: 'warn', text: `A new minor version can stop serving old APIs. Check that what you run works with ${minorOf(target.version)}.` });
  return out;
}

export interface UpgradeStep {
  title: string;
  text: string;
}

export function upgradeSteps(c: HostedCluster, pools: NodePool[], target: UpgradeTarget, nodesNow: boolean): UpgradeStep[] {
  const follow = pools.filter(p => !p.spec.kubernetesVersion);
  const pinned = pools.filter(p => p.spec.kubernetesVersion);
  const replicas = c.spec.controlPlane?.replicas ?? 1;
  const nodes = follow.reduce((n, p) => n + (p.status?.replicas ?? p.spec.replicas ?? 0), 0);
  const from = currentVersion(c);
  const steps: UpgradeStep[] = [
    {
      title: 'The control plane',
      text: replicas > 1 ? `Its ${replicas} replicas are replaced one by one. The API server keeps answering.` : 'Its one replica is replaced. The API server is away for a minute or two; what runs on the nodes keeps running.',
    },
    { title: 'The add-ons', text: 'CoreDNS and kube-proxy follow the new version.' },
  ];
  if (follow.length)
    steps.push(
      nodesNow
        ? { title: `The nodes of ${listWords(follow.map(p => p.metadata.name))}`, text: `${count(nodes, 'node is', 'nodes are')} replaced, not changed in place: a new one joins, the pods move, the old one goes. Data on a node's own disk is lost.` }
        : { title: 'The nodes wait', text: `${listWords(follow.map(p => p.metadata.name))} ${follow.length === 1 ? 'stays' : 'stay'} at ${from} until you upgrade ${follow.length === 1 ? 'it' : 'them'} from ${follow.length === 1 ? 'its' : 'their'} menu. Kubernetes supports nodes up to three minor versions behind.` }
    );
  if (pinned.length) steps.push({ title: `${listWords(pinned.map(p => p.metadata.name))} ${pinned.length === 1 ? 'stays' : 'stay'} as ${pinned.length === 1 ? 'it is' : 'they are'}`, text: `${pinned.length === 1 ? 'It has a version of its own' : 'They have versions of their own'}. Upgrade ${pinned.length === 1 ? 'it' : 'them'} when you want.` });
  return steps;
}

const copy = <T>(o: T): T => JSON.parse(JSON.stringify(o));

/** The objects the upgrade writes: the cluster, and before it the pools that must not follow. */
export function upgradeChange(c: HostedCluster, pools: NodePool[], version: string, nodesNow: boolean): { after: HostedCluster; pools: { before: NodePool; after: NodePool }[] } {
  const after = copy(c);
  after.spec.kubernetesVersion = version;
  const keep = nodesNow ? [] : pools.filter(p => !p.spec.kubernetesVersion && !p.metadata.deletionTimestamp);
  return {
    after,
    pools: keep.map(before => {
      const p = copy(before);
      p.spec.kubernetesVersion = currentVersion(c);
      return { before, after: p };
    }),
  };
}

export const upgradeTitle = (c: HostedCluster, version: string) => `Upgrade ${titleOf(c)} to ${version}`;
