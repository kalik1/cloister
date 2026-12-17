/*
 * The top bar's search: clusters, pools, machines, hosts, boot media and
 * providers by name, display name, version, address, label. Every word
 * typed must be found; names that start with it come first.
 */

import { count } from './format';
import { titleOf } from './names';
import { clusterPhase, hostPhase, machinePhase, mediaPhase, poolPhase, providerPhase, Tone } from './phase';
import { BootMedia, Host, HostedCluster, NodePool, NodeProvider } from './types';

export type HitKind = 'cluster' | 'pool' | 'machine' | 'host' | 'media' | 'provider';

export interface Hit {
  key: string;
  kind: HitKind;
  title: string;
  /** Where it belongs, or what it is, in a few words. */
  detail: string;
  tone: Tone;
  state: string;
  name: string;
  cluster?: string;
  pool?: string;
}

export interface SearchSource {
  clusters: HostedCluster[];
  pools: NodePool[];
  hosts: Host[];
  media: BootMedia[];
  providers: NodeProvider[];
}

export const KIND_WORDS: Record<HitKind, string> = { cluster: 'Cluster', pool: 'Node pool', machine: 'Node', host: 'Host', media: 'Boot media', provider: 'Provider' };

const KIND_ORDER: HitKind[] = ['cluster', 'pool', 'machine', 'host', 'media', 'provider'];

export function search(q: string, s: SearchSource, max = 12): Hit[] {
  const words = q.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return [];
  const out: { hit: Hit; rank: number }[] = [];
  const add = (hit: Hit, texts: (string | undefined)[]) => {
    const all = texts.filter(Boolean).join(' ').toLowerCase();
    if (!words.every(w => all.includes(w))) return;
    const n = hit.name.toLowerCase();
    const t = hit.title.toLowerCase();
    const starts = n === words[0] || t === words[0] ? 0 : n.startsWith(words[0]) || t.startsWith(words[0]) ? 1 : 2;
    out.push({ hit, rank: starts * 10 + KIND_ORDER.indexOf(hit.kind) });
  };
  const labels = (o: { metadata: { labels?: Record<string, string> } }) => Object.entries(o.metadata.labels ?? {}).map(([k, v]) => `${k}=${v}`).join(' ');
  for (const c of s.clusters) {
    const p = clusterPhase(c);
    const name = c.metadata.name;
    add({ key: `c/${name}`, kind: 'cluster', name, title: titleOf(c), detail: c.status?.version ?? c.spec.kubernetesVersion, tone: p.tone, state: p.word }, [name, c.spec.displayName, c.spec.description, c.status?.version, c.status?.endpoint, labels(c), 'cluster']);
  }
  for (const p of s.pools) {
    const w = poolPhase(p);
    const name = p.metadata.name;
    const cluster = p.spec.clusterName;
    add({ key: `p/${cluster}/${name}`, kind: 'pool', name, title: name, detail: `in ${cluster}, ${count(p.status?.replicas ?? 0, 'node')}`, tone: w.tone, state: w.word, cluster }, [name, cluster, p.spec.provider, p.status?.version, 'pool']);
    for (const m of p.status?.machines ?? []) {
      const mw = machinePhase(m);
      add({ key: `m/${cluster}/${m.name}`, kind: 'machine', name: m.name, title: m.nodeName || m.name, detail: `in ${cluster}, pool ${name}`, tone: mw.tone, state: mw.word, cluster, pool: name }, [m.name, m.nodeName, ...(m.addresses ?? []), cluster, 'node machine']);
    }
  }
  for (const h of s.hosts) {
    const w = hostPhase(h);
    const i = h.status?.inventory;
    add({ key: `h/${h.metadata.name}`, kind: 'host', name: h.metadata.name, title: h.spec?.hostname || h.metadata.name, detail: [i?.manufacturer, i?.product].filter(Boolean).join(' ') || 'physical machine', tone: w.tone, state: w.word }, [
      h.metadata.name, h.spec?.hostname, i?.manufacturer, i?.product, i?.serialNumber, labels(h), ...(i?.nics ?? []).flatMap(n => [n.mac, ...(n.addresses ?? [])]), 'host',
    ]);
  }
  for (const m of s.media) {
    const w = mediaPhase(m);
    add({ key: `b/${m.metadata.name}`, kind: 'media', name: m.metadata.name, title: m.metadata.name, detail: m.spec?.description ?? 'boot media', tone: w.tone, state: w.word }, [m.metadata.name, m.spec?.description, 'boot media iso pxe']);
  }
  for (const p of s.providers) {
    const w = providerPhase(p);
    add({ key: `v/${p.metadata.name}`, kind: 'provider', name: p.metadata.name, title: p.spec.displayName, detail: 'provider', tone: w.tone, state: w.word }, [p.metadata.name, p.spec.displayName, p.spec.description, 'provider']);
  }
  return out
    .sort((a, b) => a.rank - b.rank || a.hit.title.localeCompare(b.hit.title, undefined, { numeric: true }))
    .slice(0, max)
    .map(x => x.hit);
}
