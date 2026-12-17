/*
 * CloisterProvider fills useCloister() (src/api/context.ts) from the
 * cluster Headlamp shows.
 *
 * - Install: whether cloister.magesgate.com is served (discovery), and
 *   whether the gateway, the aggregated API, answers.
 * - Lists: the FEEDS table. HostedClusters, NodePools and Hosts are watched
 *   (people wait for them: Headlamp watches a list only without
 *   refetchInterval); the rest are polled. A 404 means the kind is not
 *   served (`missing`), a 403 that the role may not list it (`forbidden`).
 * - A role bound to single clusters (spec.access) cannot list them all: the
 *   names it opened are kept in the browser (settings) and each is read on
 *   its own, with the pools of its namespace.
 * - Writes need no refresh: every write is laid over its list at once and
 *   that list is read again (src/api/fresh.ts).
 */

import { K8s } from '@kinvolk/headlamp-plugin/lib';
import React from 'react';
import { cpNamespace } from '../model/names';
import { CloisterConfig, CONFIG_NAME, GATEWAY_GROUP, GATEWAY_VERSION, HostedCluster, LABELS, NodePool, Obj, SYSTEM_NAMESPACE } from '../model/types';
import { useKnownClusters } from '../shell/settings';
import { BootMediaClass, CloisterConfigClass, HostClass, HostedClusterClass, NodePoolClass, NodeProviderClass } from './classes';
import { currentCluster, kget, objPath } from './client';
import { Capabilities, CloisterContext, CloisterData, GatewayState, InstallState, Lists, ListState, Permissions } from './context';
import { apiGroupServed, useApiGroupServed } from './discovery';
import { freshen, refetchAll, refetchKey, useFreshVersion } from './fresh';
import { useK4all } from './k4all';
import { KeyedLists, listsFor, reportList } from './keyedLists';
import { markAnswer } from './live';
import { lookupFrom } from './lookup';
import { cloisterAttrs, useCanState } from './permissions';
import { KINDS } from './resources';

export { useCloister } from './context';

/* ------------------------------------------------------------------ feeds */

interface FeedDef {
  name: keyof Lists;
  kind: string;
  cls: () => any;
  namespace?: string;
  /** Poll period (ms); absent: watched. */
  every?: number;
  labelSelector?: string;
}

const R = () => K8s.ResourceClasses as any;

/** Every list Cloister keeps, and how. */
export const FEEDS: FeedDef[] = [
  { name: 'clusters', kind: 'HostedCluster', cls: () => HostedClusterClass },
  { name: 'pools', kind: 'NodePool', cls: () => NodePoolClass },
  { name: 'hosts', kind: 'Host', cls: () => HostClass, namespace: SYSTEM_NAMESPACE },
  { name: 'media', kind: 'BootMedia', cls: () => BootMediaClass, namespace: SYSTEM_NAMESPACE, every: 10_000 },
  { name: 'providers', kind: 'NodeProvider', cls: () => NodeProviderClass, every: 30_000 },
  { name: 'configs', kind: 'CloisterConfig', cls: () => CloisterConfigClass, every: 30_000 },
  { name: 'pods', kind: 'Pod', cls: () => R().Pod, every: 30_000, labelSelector: LABELS.cluster },
  { name: 'nodes', kind: 'Node', cls: () => R().Node, every: 60_000 },
  { name: 'namespaces', kind: 'Namespace', cls: () => R().Namespace, every: 60_000 },
  { name: 'storageClasses', kind: 'StorageClass', cls: () => R().StorageClass, every: 60_000 },
];

const EMPTY_LIST: ListState<any> = { items: [], error: null, loaded: false, missing: false, forbidden: false };
const EMPTY_LISTS = Object.fromEntries(FEEDS.map(f => [f.name, EMPTY_LIST])) as unknown as Lists;

/** A Headlamp list as a ListState. */
function useListState(cls: any, opts: Record<string, any>): ListState {
  const res = cls.useList(opts) as any;
  const fetching = !!res.isFetching;
  const failed = res.error;
  React.useEffect(() => {
    if (fetching) return;
    const status = Number(failed?.status);
    markAnswer(failed && status !== 404 && status !== 403 ? String(failed.message ?? 'The API server did not answer') : null);
  }, [fetching, failed]);
  const items: any[] | null = res.items ?? res[0] ?? null;
  const error = res.error ?? res[1] ?? null;
  // Headlamp may hand back a new array on every render: key on what changed.
  const sig = items ? items.map(i => `${i?.metadata?.uid}:${i?.metadata?.resourceVersion}`).join(',') : 'null';
  const errSig = error ? `${error.status}:${error.message}` : '';
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const out = React.useMemo(() => (items ?? []).map((i: any) => (i?.jsonData ?? i) as Obj), [sig]);
  const loaded = items !== null || !!error;
  const missing = !!error && (error.status === 404 || /not found|could not find/i.test(String(error.message ?? '')));
  const forbidden = !!error && error.status === 403;
  // eslint-disable-next-line react-hooks/exhaustive-deps
  return React.useMemo(() => ({ items: out, error, loaded, missing, forbidden }), [out, errSig, loaded]);
}

const Feed = React.memo(function Feed({ def, listKey, report }: { def: FeedDef; listKey: string; report: (key: string, name: keyof Lists, s: ListState) => void }) {
  // A polled list is read again when Cloister writes its kind or refresh() is called: the counter changes
  // the query, which Headlamp fetches at once instead of answering from its cache.
  useFreshVersion();
  const again = def.every ? refetchKey(def.kind) : '';
  const opts: Record<string, any> = {};
  if (def.namespace) opts.namespace = def.namespace;
  if (def.every) opts.refetchInterval = def.every;
  if (def.labelSelector) opts.labelSelector = def.labelSelector;
  if (again) opts.cloisterRead = again;
  const st = useListState(def.cls(), opts);
  React.useEffect(() => report(listKey, def.name, st), [listKey, def.name, st, report]);
  return null;
});

/* ------------------------------------------------- clusters opened by name */

/** Reads the named clusters and the pools of their namespaces one by one, every 10 s, while the role cannot list them. */
function useNamedClusters(names: string[], on: boolean): { clusters: HostedCluster[]; pools: NodePool[]; loaded: boolean } {
  const [st, setSt] = React.useState<{ clusters: HostedCluster[]; pools: NodePool[]; loaded: boolean }>({ clusters: [], pools: [], loaded: false });
  const fresh = useFreshVersion();
  const sig = names.join(',');
  React.useEffect(() => {
    if (!on) return;
    let alive = true;
    const read = async () => {
      const wanted = sig ? sig.split(',') : [];
      const got = await Promise.all(
        wanted.map(async n => ({
          cluster: await kget<HostedCluster>(objPath(KINDS.HostedCluster.apiVersion, KINDS.HostedCluster.plural, n)).catch(() => null),
          pools: await kget<{ items?: NodePool[] }>(objPath(KINDS.NodePool.apiVersion, KINDS.NodePool.plural, undefined, cpNamespace(n)))
            .then(l => l.items ?? [])
            .catch(() => []),
        }))
      );
      if (alive) setSt({ clusters: got.map(g => g.cluster).filter((c): c is HostedCluster => !!c), pools: got.flatMap(g => g.pools), loaded: true });
    };
    read();
    const id = window.setInterval(read, 10_000);
    return () => {
      alive = false;
      window.clearInterval(id);
    };
  }, [sig, on, fresh]);
  return st;
}

/* ---------------------------------------------------------------- install */

function useInstall(cluster: string, gen: number): InstallState {
  const [st, setSt] = React.useState<InstallState>({ status: 'checking' });
  React.useEffect(() => {
    let alive = true;
    apiGroupServed(KINDS.HostedCluster.apiVersion.split('/')[0]).then(served => {
      if (!alive) return;
      if (served === true) setSt({ status: 'ready' });
      else if (served === false) setSt({ status: 'notInstalled' });
      else setSt({ status: 'unknown', reason: 'The API server did not say which APIs it serves. Check the connection and try again.' });
    });
    return () => {
      alive = false;
    };
  }, [cluster, gen]);
  return st;
}

/** Whether the gateway answers: asked at its version, since the group stays listed while its service is down. Asked again every minute. */
function useGateway(cluster: string, gen: number): GatewayState {
  const [st, setSt] = React.useState<GatewayState>('checking');
  React.useEffect(() => {
    let alive = true;
    const ask = () =>
      kget(`/apis/${GATEWAY_VERSION}`).then(
        () => alive && setSt('ready'),
        (e: any) => {
          if (!alive) return;
          const s = Number(e?.status);
          // A 403 comes from the API server's own check: the gateway is there.
          setSt(s === 403 ? 'ready' : s === 404 ? 'missing' : s === 502 || s === 503 ? 'unavailable' : 'unknown');
        }
      );
    ask();
    const id = window.setInterval(ask, 60_000);
    return () => {
      alive = false;
      window.clearInterval(id);
    };
  }, [cluster, gen]);
  return st;
}

/* ------------------------------------------------------------ permissions */

function usePermissions(): Permissions {
  return {
    manageClusters: useCanState(cloisterAttrs('create', 'hostedclusters')),
    managePools: useCanState(cloisterAttrs('create', 'nodepools')),
    scalePools: useCanState(cloisterAttrs('patch', 'nodepools', { subresource: 'scale' })),
    manageProviders: useCanState(cloisterAttrs('create', 'nodeproviders')),
    manageHosts: useCanState(cloisterAttrs('update', 'hosts', { namespace: SYSTEM_NAMESPACE })),
    manageMedia: useCanState(cloisterAttrs('create', 'bootmedia', { namespace: SYSTEM_NAMESPACE })),
    manageConfig: useCanState(cloisterAttrs('update', 'cloisterconfigs', { name: CONFIG_NAME })),
    downloadMedia: useCanState({ verb: 'create', group: GATEWAY_GROUP, resource: 'bootmedia', subresource: 'download' }),
  };
}

/** A clock in step for every view. */
function useClock(every: number): number {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), every);
    return () => window.clearInterval(id);
  }, [every]);
  return now;
}

/* --------------------------------------------------------------- provider */

export function CloisterProvider({ children }: { children: React.ReactNode }) {
  const cluster = currentCluster();
  const [gen, setGen] = React.useState(0);
  const refresh = React.useCallback(() => {
    setGen(g => g + 1);
    refetchAll();
  }, []);
  const install = useInstall(cluster, gen);
  const gateway = useGateway(cluster, gen);
  const capabilities: Capabilities = {
    gateway,
    kubevirt: useApiGroupServed('kubevirt.io'),
    metrics: useApiGroupServed('metrics.k8s.io'),
    certManager: useApiGroupServed('cert-manager.io'),
    k4all: useK4all(),
  };
  const capSig = JSON.stringify(capabilities);
  const permissions = usePermissions();
  const permSig = JSON.stringify(permissions);
  const now = useClock(15_000);

  const keyRef = React.useRef(cluster);
  keyRef.current = cluster;
  const [keyed, setKeyed] = React.useState<KeyedLists>(() => ({ key: cluster, lists: EMPTY_LISTS }));
  const report = React.useCallback((key: string, name: keyof Lists, s: ListState) => setKeyed(prev => reportList(prev, key, keyRef.current, name, s, EMPTY_LISTS)), []);
  const lists = listsFor(keyed, cluster, EMPTY_LISTS);

  const known = useKnownClusters(cluster);
  const named = useNamedClusters(known.names, lists.clusters.forbidden);

  const fresh = useFreshVersion();
  const value = React.useMemo<CloisterData>(() => {
    const read: Lists = { ...lists };
    if (lists.clusters.forbidden) {
      read.clusters = { ...lists.clusters, items: named.clusters, loaded: named.loaded };
      if (lists.pools.forbidden) read.pools = { ...lists.pools, items: named.pools, loaded: named.loaded };
    }
    const merged: Lists = { ...read };
    for (const f of FEEDS) {
      const l = merged[f.name] as ListState;
      const items = l.loaded ? freshen(f.kind, l.items, Date.now(), f.namespace) : l.items;
      if (items !== l.items) (merged as any)[f.name] = { ...l, items };
    }
    return {
      ...merged,
      cluster,
      install,
      capabilities,
      permissions,
      config: (merged.configs.items.find(c => c.metadata.name === CONFIG_NAME) as CloisterConfig | undefined) ?? null,
      now,
      known,
      // Tasks wait for the cluster's own answer, never for Cloister's writes: get reads the lists as they came.
      get: lookupFrom(new Map(FEEDS.map(f => [f.kind, read[f.name] as ListState]))),
      refresh,
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lists, named, known, cluster, install, capSig, permSig, refresh, fresh, now]);

  return (
    <>
      {install.status === 'ready' && FEEDS.map(f => <Feed key={`${cluster}|${f.name}`} def={f} listKey={cluster} report={report} />)}
      <CloisterContext.Provider value={value}>{children}</CloisterContext.Provider>
    </>
  );
}
