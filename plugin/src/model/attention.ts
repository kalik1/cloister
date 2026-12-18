/*
 * Needs attention: every problem Cloister sees, worst first, each with the
 * page that fixes it. Pure: the Overview, a cluster's page and the app-bar
 * badge ask the same function.
 */

import { count, listWords, ms, spanWords } from './format';
import { titleOf } from './names';
import { awaitedNodes, clusterPhase, hostPhase, poolPhase, Tone } from './phase';
import { plain } from './plain';
import { restoreLeftItDown } from './restore';
import { BootMedia, CloisterConfig, condition, Host, HostedCluster, NodePool, NodeProvider } from './types';
import { allOf } from './verdict';
import { currentVersion, poolSkews, upgradeTargets } from './version';

export type FixView = 'clusters' | 'pools' | 'providers' | 'hosts' | 'settings';

export interface Attention {
  key: string;
  /** idle: a note (a patch to install), not a problem. */
  tone: Extract<Tone, 'err' | 'warn' | 'idle'>;
  title: string;
  detail?: string;
  /** The hosted cluster it is about. */
  cluster?: string;
  fix?: { label: string; view: FixView; a?: string; b?: string; c?: string };
}

export interface AttentionInput {
  now: number;
  clusters: HostedCluster[];
  pools: NodePool[];
  providers: NodeProvider[];
  hosts: Host[];
  media: BootMedia[];
  config: CloisterConfig | null;
  /** The gateway is missing or down. */
  gatewayDown?: boolean;
}

const MIN = 60_000;
const DAY = 24 * 60 * MIN;
/** A change that takes longer than this is worth a look. */
const SLOW_BUILD = 30 * MIN;
const SLOW_DELETE = 15 * MIN;
/** A snapshot older than this, with snapshots on, is worth a look (the default plan runs every 6 hours). */
const OLD_SNAPSHOT = DAY + 2 * 60 * MIN;

const RANK = { err: 0, warn: 1, idle: 2 };

/** When a condition last changed, in ms. */
const since = (c: HostedCluster, type: string) => ms(condition(c, type)?.lastTransitionTime);

function ofCluster(c: HostedCluster, pools: NodePool[], i: AttentionInput): Attention[] {
  const out: Attention[] = [];
  const name = c.metadata.name;
  const title = titleOf(c);
  const ph = clusterPhase(c);
  const to = (label: string, tab: string) => ({ label, view: 'clusters' as const, a: name, b: tab });
  const add = (id: string, x: Omit<Attention, 'key' | 'cluster'>) => out.push({ key: `${name}/${id}`, cluster: name, ...x });
  if (c.metadata.deletionTimestamp) {
    const took = i.now - (ms(c.metadata.deletionTimestamp) ?? i.now);
    if (took > SLOW_DELETE) add('deleting', { tone: 'warn', title: `${title} has been deleting for ${spanWords(took)}`, detail: c.status?.message, fix: to('See what is left', 'summary') });
    return out;
  }
  const awaited = awaitedNodes(c);
  const restore = c.status?.etcd?.restore;
  if (restoreLeftItDown(c)) add('restore', { tone: 'err', title: `${title} is stopped: a snapshot could not be restored`, detail: restore?.message, fix: to('Open its backups', 'backups') });
  else if (c.status?.phase === 'Failed') add('failed', { tone: 'err', title: `${title} failed`, detail: c.status?.message, fix: to('See what failed', 'summary') });
  else if (c.status?.phase === 'Degraded') {
    const off = (type: string) => condition(c, type)?.status === 'False';
    const [label, tab] = off('EtcdReady') || off('ControlPlaneReady') ? ['Open its control plane', 'control-plane'] : off('NodesReady') ? ['Open its nodes', 'nodes'] : ['See what is wrong', 'summary'];
    add('degraded', { tone: 'warn', title: `${title} is degraded`, detail: plain(c.status?.message), fix: to(label, tab) });
  } else if (awaited) {
    const from = since(c, 'NodesReady');
    if (from !== null && i.now - from > SLOW_BUILD) add('slow', { tone: 'warn', title: `${title} has waited for ${awaited} for ${spanWords(i.now - from)}`, detail: plain(condition(c, 'NodesReady')?.message), fix: to('Open its nodes', 'nodes') });
  } else if (ph.tone === 'move') {
    const from = since(c, 'Ready') ?? ms(c.metadata.creationTimestamp);
    if (from !== null && i.now - from > SLOW_BUILD) add('slow', { tone: 'warn', title: `${title} takes long: ${ph.word.toLowerCase()} for ${spanWords(i.now - from)}`, detail: c.status?.message, fix: to('See where it stands', 'summary') });
  }
  const isolated = condition(c, 'Isolated');
  // A pool on a network that somebody allowed is a choice: the isolation panel shows it, nothing is to repair.
  if (isolated?.status === 'False' && isolated.reason !== 'OtherNetwork') add('isolation', { tone: 'warn', title: `${title} is not fully isolated`, detail: isolated.message, fix: to('See what is missing', 'summary') });
  for (const p of pools) {
    const pool = p.metadata.name;
    if (p.status?.phase === 'Blocked') add(`pool/${pool}`, { tone: 'err', title: `Pool ${pool} of ${title} is blocked`, detail: plain(p.status?.message), fix: { label: 'Open the pool', view: 'pools', a: name, b: pool } });
    // The cluster's own line says it already when its message names the pool.
    else if (p.status?.phase === 'Degraded' && !(c.status?.phase === 'Degraded' && new RegExp(`\\bpool ${pool}\\b`, 'i').test(c.status.message ?? ''))) {
      const bad = (p.status.machines ?? []).filter(m => !m.ready && m.phase !== 'Deleting');
      add(`pool/${pool}`, {
        tone: 'warn',
        title: `Pool ${pool} of ${title} is degraded`,
        detail: plain(p.status?.message) || (bad.length ? `${count(bad.length, 'node')} not ready: ${listWords(bad.slice(0, 3).map(m => m.name))}.` : poolPhase(p).word),
        fix: to('Open its nodes', 'nodes'),
      });
    }
  }
  if (restore?.result === 'Failed' && !restoreLeftItDown(c) && i.now - (ms(restore.completedAt) ?? 0) < DAY)
    add('restore', { tone: 'warn', title: `A snapshot of ${title} was not restored`, detail: restore.message, fix: to('Open its backups', 'backups') });
  const last = c.status?.etcd?.lastSnapshot;
  if (c.spec.etcd?.snapshots?.enabled && last) {
    const at = ms(last.time);
    if (last.result === 'Failed') add('snapshot', { tone: 'warn', title: `The last etcd snapshot of ${title} failed`, detail: last.message, fix: to('Open its backups', 'backups') });
    else if (at !== null && i.now - at > OLD_SNAPSHOT) add('snapshot', { tone: 'warn', title: `The last etcd snapshot of ${title} is ${spanWords(i.now - at)} old`, fix: to('Open its backups', 'backups') });
  }
  for (const s of poolSkews(pools, c, currentVersion(c)).filter(x => !x.follows && x.minorsBehind >= 2))
    add(`skew/${s.pool.metadata.name}`, {
      tone: s.blocks ? 'err' : 'warn',
      title: `Pool ${s.pool.metadata.name} of ${title} is ${s.minorsBehind} versions behind its control plane`,
      detail: s.blocks ? 'Kubernetes does not support nodes this old.' : 'At more than three, Kubernetes no longer supports its nodes.',
      fix: { label: 'Open the pool', view: 'pools', a: name, b: s.pool.metadata.name },
    });
  const supported = condition(c, 'VersionSupported');
  if (supported?.status === 'False') add('version', { tone: 'warn', title: `The version of ${title} needs a look`, detail: supported.message, fix: to('See its version', 'summary') });
  else if (c.status?.phase === 'Ready') {
    const patch = upgradeTargets(currentVersion(c), i.config?.status?.kubernetesVersions ?? []).find(t => t.kind === 'patch');
    if (patch) add('patch', { tone: 'idle', title: `${title} can be upgraded to ${patch.version}`, detail: `Fixes for the version it runs, ${currentVersion(c)}.`, fix: to('See the upgrade', 'upgrade') });
  }
  return out;
}

export const ENGINE_WORDS: Record<string, string> = { 'cluster-api': 'Cluster API', 'kubeadm-bootstrap': 'the node bootstrapper', kamaji: 'Kamaji', 'cert-manager': 'cert-manager' };

export function attention(i: AttentionInput): Attention[] {
  const out: Attention[] = [];
  const engine = (i.config?.status?.engine ?? []).filter(e => !e.ready);
  if (engine.length)
    out.push({
      key: 'engine',
      tone: 'err',
      title: `The engine is not complete: ${listWords(engine.map(e => ENGINE_WORDS[e.name] ?? e.name))}`,
      detail: `${engine.map(e => e.message).filter(Boolean).join(' ') || 'A part is missing or not ready.'} What runs keeps running; nothing new is made.`,
      fix: { label: 'Open the engine', view: 'settings', a: 'engine' },
    });
  if (i.gatewayDown)
    out.push({ key: 'gateway', tone: 'warn', title: 'The gateway does not answer', detail: 'Workloads, logs and kubeconfigs of hosted clusters cannot be reached from here.', fix: { label: 'Open the engine', view: 'settings', a: 'engine' } });
  for (const c of i.clusters) out.push(...ofCluster(c, i.pools.filter(p => p.spec.clusterName === c.metadata.name), i));
  for (const p of i.providers) {
    const used = p.status?.pools ?? 0;
    if (p.status && !p.status.ready && p.spec.enabled !== false && used > 0)
      out.push({
        key: `provider/${p.metadata.name}`,
        tone: 'err',
        title: `Provider ${p.spec.displayName} is not ready, and ${used === 1 ? 'a pool uses it' : `${used} pools use it`}`,
        detail: p.status.missing?.length ? `Missing: ${listWords(p.status.missing)}.` : undefined,
        fix: { label: 'Open the provider', view: 'providers', a: 'provider', b: p.metadata.name },
      });
  }
  const waiting = i.hosts.filter(h => h.status?.phase === 'Discovered' && !h.spec?.approved);
  if (waiting.length)
    out.push({
      key: 'hosts/approval',
      tone: 'warn',
      title: waiting.length === 1 ? `Host ${waiting[0].spec?.hostname || waiting[0].metadata.name} waits for your approval` : `${waiting.length} hosts wait for your approval`,
      detail: 'A machine that enrolled itself is installed only after a person says so.',
      fix: waiting.length === 1 ? { label: 'Review it', view: 'hosts', a: 'host', b: waiting[0].metadata.name } : { label: 'Review them', view: 'hosts' },
    });
  for (const h of i.hosts) {
    const name = h.metadata.name;
    const fix = { label: 'Open the host', view: 'hosts' as const, a: 'host', b: name };
    if (h.status?.phase === 'Failed') out.push({ key: `host/${name}`, tone: 'err', title: `Host ${name} failed`, detail: h.status.message, fix });
    else if (h.status?.phase === 'Offline' && h.status.claimedBy) out.push({ key: `host/${name}`, tone: 'warn', title: `Host ${name} of ${h.status.claimedBy.cluster} is offline`, detail: h.status.message, fix });
    else if (h.status?.phase === 'Releasing')
      out.push({ key: `host/${name}`, tone: 'idle', title: `Host ${name} ${hostPhase(h).word.toLowerCase()}`, detail: h.status.message || 'It left its pool. Start it from the Cloister media to wipe it and use it again.', fix });
  }
  for (const m of i.media) {
    const name = m.metadata.name;
    const fix = { label: 'Open the media', view: 'hosts' as const, a: 'media', b: 'item', c: name };
    if (m.status?.phase === 'Failed') out.push({ key: `media/${name}`, tone: 'warn', title: `Boot media ${name} could not be prepared`, detail: m.status.message, fix });
    const end = ms(m.status?.expiresAt);
    if (m.status?.phase === 'Ready' && m.spec?.autoApprove && (end === null || end - i.now > 7 * DAY))
      out.push({ key: `media/${name}/auto`, tone: 'idle', title: `Boot media ${name} lets machines in without asking`, detail: 'Anyone who boots it gets into your inventory and can be installed. Keep such media short-lived.', fix });
  }
  return out.sort((a, b) => RANK[a.tone] - RANK[b.tone]);
}

export interface Summary {
  tone: Tone;
  text: string;
  /** What needs a person (notes such as "can be upgraded" are not in it). */
  problems: Attention[];
}

/** One tone and one line for the top bar and the app-bar badge. */
export function summarize(clusters: HostedCluster[], items: Attention[]): Summary {
  const problems = items.filter(a => a.tone !== 'idle');
  if (problems.length) return { tone: problems[0].tone, text: problems.length === 1 ? problems[0].title : `${problems.length} things need attention`, problems };
  const moving = clusters.filter(c => clusterPhase(c).tone === 'move');
  const waiting = moving.filter(c => awaitedNodes(c));
  if (waiting.length && waiting.length === moving.length)
    return { tone: 'move', text: waiting.length === 1 ? `${titleOf(waiting[0])} is ready, and waits for ${awaitedNodes(waiting[0])}` : `${waiting.length} clusters wait for nodes`, problems };
  if (moving.length) return { tone: 'move', text: moving.length === 1 ? `${titleOf(moving[0])}: ${clusterPhase(moving[0]).word.toLowerCase()}` : `${moving.length} clusters are changing`, problems };
  if (!clusters.length) return { tone: 'idle', text: 'No hosted cluster', problems };
  const ready = clusters.filter(c => c.status?.phase === 'Ready').length;
  const text = ready !== clusters.length ? `${ready} of ${clusters.length} clusters are ready` : ready === 1 ? `${titleOf(clusters[0])} is ready` : `${allOf(ready)} clusters are ready`;
  return { tone: ready ? 'ok' : 'idle', text, problems };
}
