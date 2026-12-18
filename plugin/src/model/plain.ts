/*
 * The operator's messages carry words of Cluster API that say nothing to
 * people. They are put in plain words where they are shown; the objects
 * and their YAML stay as they are.
 */

const WORDS: [RegExp, string | ((...m: string[]) => string)][] = [
  [/(?:(\S+): )?Waiting for a Node with spec\.providerID \S+ to exist/g, (_m, name) => `${name || 'It'} has not joined yet`],
  [/(?:Node\.Ready: )?container runtime network not ready: .*?cni plugin not initialized/g, 'its pod network is starting'],
  [/\b(\d+) of 1 nodes are\b/g, '$1 of 1 node is'],
];

export function plain(message: string): string;
export function plain(message: string | undefined): string | undefined;
export function plain(message: string | undefined): string | undefined {
  return message && WORDS.reduce((s, [re, to]) => s.replace(re, to as string), message);
}
