/*
 * A hosted cluster in Headlamp's own list of clusters (spec.access.listInHeadlamp).
 * Cloister writes the list, Headlamp reads it: three things can be asked of each
 * cluster. Was it asked for, did Cloister list it, does Headlamp show it. Headlamp
 * itself is the one that knows the last, so its own list is what counts.
 */

import { CloisterConfig, condition, HostedCluster } from './types';

/** A cluster as Headlamp knows it: its name, and the address Headlamp reaches it at. */
export interface HeadlampCluster {
  name: string;
  server?: string;
}

export const HEADLAMP_LIST_CONDITION = 'HeadlampList';

/** The end of the address Cloister gives a hosted cluster in Headlamp: the gateway's proxy of that cluster. */
export const proxyPathOf = (cluster: string) => `/apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/${cluster}/proxy`;

export type HeadlampEntry =
  /** Nobody asked for it. */
  | { state: 'off' }
  /** Headlamp shows it. */
  | { state: 'listed' }
  /** Cloister listed it; Headlamp does not show it yet, or does not read the list. */
  | { state: 'waiting'; where: string }
  /** It was asked for and cannot be listed. */
  | { state: 'blocked'; reason: string };

/**
 * Why this Cloister cannot list a cluster of this name in Headlamp, or null. Without a
 * list in the status the switch must stay off: an older Cloister does not know the
 * field, and the API server would drop it without a word.
 */
export function headlampBlock(name: string, config: CloisterConfig | null | undefined): string | null {
  const list = config?.status?.headlamp;
  if (!list) return 'This Cloister keeps no list of clusters for Headlamp: it was installed without the namespace of Headlamp (headlamp.namespace of its chart) or without the gateway, or it is older than this page.';
  if (name && name === list.clusterName) return `Headlamp calls this cluster ${list.clusterName}: a hosted cluster of that name would be shown in its place. Only a cluster with another name can be listed.`;
  // Cloister says why it cannot write the list: no namespace of Headlamp here, or its rights do not reach it.
  const written = condition(config, HEADLAMP_LIST_CONDITION);
  if (written?.status === 'False') return written.message || 'Cloister cannot write the list of clusters for Headlamp.';
  return null;
}

/**
 * Where a cluster is on its way into Headlamp's list. `shown` are the clusters Headlamp
 * has now, or null while that is not known.
 */
export function headlampEntry(c: HostedCluster, config: CloisterConfig | null | undefined, shown: HeadlampCluster[] | null): HeadlampEntry {
  const name = c.metadata.name;
  if (!c.spec.access?.listInHeadlamp) return { state: 'off' };
  // What Headlamp shows counts first: a list that Cloister cannot write now still holds what it held.
  // An entry of that name that leads elsewhere is somebody else's, from another kubeconfig of Headlamp.
  if (shown?.some(x => x.name === name && (x.server ?? '').endsWith(proxyPathOf(name)))) return { state: 'listed' };
  if (c.metadata.deletionTimestamp) return { state: 'blocked', reason: 'It is being deleted, and left the list.' };
  const list = config?.status?.headlamp;
  if (list?.clusters?.includes(name)) {
    if (shown === null) return { state: 'listed' };
    return {
      state: 'waiting',
      where: `Cloister wrote it to the ConfigMap ${list.namespace}/${list.configMap}. Headlamp reads it within a minute; if it never shows up, Headlamp does not mount that ConfigMap.`,
    };
  }
  const blocked = headlampBlock(name, config);
  if (blocked) return { state: 'blocked', reason: blocked };
  const written = condition(config, HEADLAMP_LIST_CONDITION);
  // The condition names the clusters it left out, a sentence each, and says how many did not fit.
  const sentences = (written?.message ?? '').split('. ');
  const own = sentences.find(x => x.startsWith(`${name} is not listed`));
  if (own) return { state: 'blocked', reason: own };
  if (sentences.some(x => /clusters are not listed/.test(x))) return { state: 'blocked', reason: written!.message };
  return { state: 'waiting', where: 'Cloister has not written it to the list yet.' };
}

/** The cluster with the switch on or off; off leaves no trace in the object. */
export function withHeadlamp(c: HostedCluster, on: boolean): HostedCluster {
  const after: HostedCluster = JSON.parse(JSON.stringify(c));
  const access = { ...after.spec.access };
  if (on) access.listInHeadlamp = true;
  else delete access.listInHeadlamp;
  if (Object.keys(access).length) after.spec.access = access;
  else delete after.spec.access;
  return after;
}
