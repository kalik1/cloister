/* The Overview's sentence: how many clusters are ready, and the first thing that is not. */

import { listWords } from './format';
import { titleOf } from './names';
import { clusterPhase } from './phase';
import { HostedCluster } from './types';

export function verdict(clusters: HostedCluster[]): string {
  const n = clusters.length;
  const ready = clusters.filter(c => c.status?.phase === 'Ready' && !c.metadata.deletionTimestamp).length;
  // One cluster that is not ready: what it is says it all.
  const head = ready === n ? (n === 1 ? `${titleOf(clusters[0])} is ready.` : `All ${n} clusters are ready.`) : n === 1 ? '' : `${ready} of ${n} clusters ${ready === 1 ? 'is' : 'are'} ready.`;
  const names = (want: (c: HostedCluster) => boolean) => clusters.filter(want).map(titleOf);
  const broken = clusters.filter(c => ['err', 'warn'].includes(clusterPhase(c).tone));
  const moving = names(c => clusterPhase(c).tone === 'move');
  const parts: string[] = [];
  if (broken.length === 1) parts.push(`${titleOf(broken[0])} is ${clusterPhase(broken[0]).word.toLowerCase()}${broken[0].status?.message ? `: ${broken[0].status.message}` : '.'}`);
  else if (broken.length) parts.push(`${listWords(broken.map(titleOf).slice(0, 4))} need a look.`);
  if (moving.length) parts.push(moving.length === 1 ? `${moving[0]} is ${clusterPhase(clusters.find(c => titleOf(c) === moving[0])).word.toLowerCase()}.` : `${moving.length} are changing.`);
  return [head, ...parts].filter(Boolean).join(' ') || `${titleOf(clusters[0])} is ${clusterPhase(clusters[0]).word.toLowerCase()}.`;
}
