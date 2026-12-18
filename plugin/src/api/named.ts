/*
 * The hosted clusters a role opened by name, read one by one with the pools
 * of their namespaces: what useCloister() shows while the role cannot list
 * hosted clusters. It also says which reads answered, so that a task can
 * tell "not there" from "not known": one that waits for a cluster to be
 * gone must not end because a read failed.
 */

import { cpNamespace } from '../model/names';
import { HostedCluster, NodePool } from '../model/types';
import { kget, objPath } from './client';
import { Listed } from './lookup';
import { KINDS } from './resources';

export interface Named {
  clusters: HostedCluster[];
  pools: NodePool[];
  loaded: boolean;
  /** The clusters whose read answered: with the object, or with "not found". */
  clustersRead: string[];
  /** The namespaces whose pools were listed. */
  namespacesRead: string[];
}

export const NONE_NAMED: Named = { clusters: [], pools: [], loaded: false, clustersRead: [], namespacesRead: [] };

const notFound = (e: unknown) => (e as { status?: number })?.status === 404;

/** Reads each named cluster and the pools of its namespace. A read that fails leaves its part out; only "not found" counts as an answer. */
export async function readNamed(names: string[], get: <T>(path: string) => Promise<T> = kget): Promise<Named> {
  const got = await Promise.all(
    names.map(async name => {
      const namespace = cpNamespace(name);
      const [cluster, pools] = await Promise.all([
        get<HostedCluster>(objPath(KINDS.HostedCluster.apiVersion, KINDS.HostedCluster.plural, name)).then(
          c => ({ c, read: true }),
          e => ({ c: null, read: notFound(e) })
        ),
        get<{ items?: NodePool[] }>(objPath(KINDS.NodePool.apiVersion, KINDS.NodePool.plural, undefined, namespace)).then(
          l => l.items ?? [],
          () => null
        ),
      ]);
      return { name, namespace, cluster: cluster.c, read: cluster.read, pools };
    })
  );
  return {
    clusters: got.map(g => g.cluster).filter((c): c is HostedCluster => !!c),
    pools: got.flatMap(g => g.pools ?? []),
    loaded: true,
    clustersRead: got.filter(g => g.read).map(g => g.name),
    namespacesRead: got.filter(g => g.pools).map(g => g.namespace),
  };
}

/**
 * The lists tasks look into (lookupFrom), by kind. Where the role cannot
 * list hosted clusters (and pools), the ones read by name stand in: the
 * list's own state is the refusal, and a task that looked there would wait
 * for ever for a cluster the page shows.
 */
export function taskLists(byKind: Map<string, Listed & { forbidden?: boolean }>, named: Named): Map<string, Listed> {
  const out = new Map<string, Listed>(byKind);
  if (!byKind.get('HostedCluster')?.forbidden) return out;
  out.set('HostedCluster', { items: named.clusters, loaded: named.loaded, error: null, answered: (_namespace, name) => named.clustersRead.includes(name) });
  if (byKind.get('NodePool')?.forbidden) out.set('NodePool', { items: named.pools, loaded: named.loaded, error: null, answered: namespace => !!namespace && named.namespacesRead.includes(namespace) });
  return out;
}
