/* The Overview's sentence: how many clusters are ready, what they still wait for, and the first thing that is not well. */

import { listWords } from './format';
import { titleOf } from './names';
import { awaitedNodes, clusterPhase } from './phase';
import { HostedCluster } from './types';

/** "Both", "All 3". */
export const allOf = (n: number) => (n === 2 ? 'Both' : `All ${n}`);

const word = (c: HostedCluster) => clusterPhase(c).word.toLowerCase();

export function verdict(clusters: HostedCluster[]): string {
  const n = clusters.length;
  const isReady = (c: HostedCluster) => c.status?.phase === 'Ready' && !c.metadata.deletionTimestamp;
  const ready = clusters.filter(isReady).length;
  const waiting = clusters.filter(c => awaitedNodes(c));
  const one = n === 1 ? clusters[0] : null;
  if (one && isReady(one)) return `${titleOf(one)} is ready${waiting.length ? `, and waits for ${awaitedNodes(one)}` : ''}.`;
  // One cluster that is not ready: what it is says it all.
  const head = one ? '' : ready === n ? `${allOf(n)} clusters are ready.` : `${ready} of ${n} clusters ${ready === 1 ? 'is' : 'are'} ready.`;
  const broken = clusters.filter(c => ['err', 'warn'].includes(clusterPhase(c).tone));
  const moving = clusters.filter(c => clusterPhase(c).tone === 'move' && !isReady(c));
  const parts: string[] = [];
  if (broken.length === 1) parts.push(`${titleOf(broken[0])} is ${word(broken[0])}${broken[0].status?.message ? `: ${broken[0].status.message}` : '.'}`);
  else if (broken.length) parts.push(`${listWords(broken.map(titleOf).slice(0, 4))} need a look.`);
  if (moving.length) parts.push(moving.length === 1 ? `${titleOf(moving[0])} is ${word(moving[0])}.` : `${moving.length} are changing.`);
  if (waiting.length) parts.push(waiting.length === 1 ? `${titleOf(waiting[0])} waits for ${awaitedNodes(waiting[0])}.` : `${listWords(waiting.map(titleOf).slice(0, 4))} wait for nodes.`);
  return [head, ...parts].filter(Boolean).join(' ') || `${titleOf(clusters[0])} is ${word(clusters[0])}.`;
}
