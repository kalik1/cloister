/*
 * useCloister(): what every view reads, as types and a React context.
 * The provider that fills it from the cluster is src/api/cloister.tsx;
 * tests fill it with src/model/fixtures.ts (fixtureData) and no mock.
 */

import React from 'react';
import { Lookup } from '../model/tasks';
import { BootMedia, CloisterConfig, Host, HostedCluster, NodePool, NodeProvider, Obj } from '../model/types';

export interface ListState<T extends Obj = Obj> {
  items: T[];
  error: any;
  loaded: boolean;
  /** The kind is not served on this cluster (CRD missing). */
  missing: boolean;
  /** The user may not list it. */
  forbidden: boolean;
}

/** A list's items once it answered without an error; null while loading, when denied, or after an error (which is not "none"). */
export function readItems<T extends Obj>(l: ListState<T>): T[] | null {
  return l.loaded && !l.error ? l.items : null;
}

export type InstallState =
  | { status: 'checking' }
  /** cloister.magesgate.com is not served. */
  | { status: 'notInstalled' }
  /** Discovery could not tell. */
  | { status: 'unknown'; reason: string }
  | { status: 'ready' };

/** The aggregated API that reaches into hosted clusters (docs/ARCHITECTURE.md "Gateway API"). */
export type GatewayState = 'checking' | 'ready' | 'missing' | 'unavailable' | 'unknown';

export interface Capabilities {
  gateway: GatewayState;
  /** kubevirt.io is served. */
  kubevirt: boolean | null;
  /** metrics.k8s.io is served (use of CPU and memory now). */
  metrics: boolean | null;
  /** cert-manager.io is served (certificates and when they expire). */
  certManager: boolean | null;
  /** k4all runs this cluster. */
  k4all: boolean;
}

/** What the current user may do on every cluster (null while asking). Per cluster: useClusterRights. */
export interface Permissions {
  /** Create, change and delete HostedClusters. */
  manageClusters: boolean | null;
  /** Create, change and delete NodePools. */
  managePools: boolean | null;
  /** Change a NodePool's replicas through its scale subresource. */
  scalePools: boolean | null;
  manageProviders: boolean | null;
  manageHosts: boolean | null;
  manageMedia: boolean | null;
  manageConfig: boolean | null;
  downloadMedia: boolean | null;
}

export interface Lists {
  clusters: ListState<HostedCluster>;
  pools: ListState<NodePool>;
  providers: ListState<NodeProvider>;
  /** Physical machines (cloister-system). */
  hosts: ListState<Host>;
  media: ListState<BootMedia>;
  configs: ListState<CloisterConfig>;
  /** Pods of hosted clusters here (control planes, etcd, node pods, launcher pods of node VMs), by Cloister's label. */
  pods: ListState;
  /** The management cluster's own. */
  nodes: ListState;
  namespaces: ListState;
  storageClasses: ListState;
}

export interface CloisterData extends Lists {
  /** The management cluster's name in Headlamp. */
  cluster: string;
  install: InstallState;
  capabilities: Capabilities;
  permissions: Permissions;
  /** The one CloisterConfig, when there is one and the role reads it. */
  config: CloisterConfig | null;
  /** A clock for ages and expiries, in step for every view (updated every 15 s). */
  now: number;
  /** Clusters opened by name, for a role that cannot list them all. */
  known: { names: string[]; add: (name: string) => void; remove: (name: string) => void };
  /** The live object of a kind ("HostedCluster"...): undefined while its list is not loaded, null when absent. */
  get: Lookup;
  refresh: () => void;
}

export const CloisterContext = React.createContext<CloisterData | null>(null);

export function useCloister(): CloisterData {
  const v = React.useContext(CloisterContext);
  if (!v) throw new Error('useCloister outside CloisterProvider');
  return v;
}

/** A hosted cluster and its pools, from the lists. */
export function useHostedCluster(name: string | undefined): { cluster: HostedCluster | null; pools: NodePool[]; loading: boolean } {
  const v = useCloister();
  return React.useMemo(
    () => ({
      cluster: v.clusters.items.find(c => c.metadata.name === name) ?? null,
      pools: v.pools.items.filter(p => p.spec.clusterName === name),
      loading: !v.clusters.loaded,
    }),
    [v.clusters, v.pools, name]
  );
}
