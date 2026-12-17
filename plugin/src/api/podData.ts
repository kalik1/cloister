/*
 * What runs here for one hosted cluster, read while its page is open: the
 * pods, snapshot Jobs, claims and events of its two namespaces, what they
 * use now, and their logs. Objects of the hosted cluster itself come
 * through the gateway (src/api/gateway.ts).
 */

import React from 'react';
import { Obj } from '../model/types';
import { ktext } from './client';
import { PolledList, usePolledList } from './polled';

export type Role = 'control-plane' | 'etcd' | 'etcd-snapshot' | 'autoscaler';

const path = (group: string, ns: string, resource: string) => `${group ? `/apis/${group}` : '/api/v1'}/namespaces/${ns}/${resource}`;

export const usePodsIn = (ns: string | null): PolledList => usePolledList(ns && path('', ns, 'pods'), {}, 10_000);
export const useClaimsIn = (ns: string | null): PolledList => usePolledList(ns && path('', ns, 'persistentvolumeclaims'), {}, 60_000);
export const useJobsIn = (ns: string | null): PolledList => usePolledList(ns && path('batch/v1', ns, 'jobs'));
export const useCronJobsIn = (ns: string | null): PolledList => usePolledList(ns && path('batch/v1', ns, 'cronjobs'), {}, 60_000);
export const usePodMetricsIn = (ns: string | null): PolledList => usePolledList(ns && path('metrics.k8s.io/v1beta1', ns, 'pods'), {}, 30_000);

/** The events about a hosted cluster: in its two namespaces, and those of the HostedCluster (cluster-scoped objects' events are kept in "default"). */
export function useClusterEvents(name: string, cp: string, nodes: string): { items: Obj[]; loaded: boolean; denied: boolean; error: string | null; reload: () => void } {
  const a = usePolledList(path('', cp, 'events'));
  const b = usePolledList(path('', nodes, 'events'));
  const c = usePolledList(path('', 'default', 'events'), { fieldSelector: `involvedObject.kind=HostedCluster,involvedObject.name=${name}` });
  return React.useMemo(() => {
    const all = [a, b, c];
    const failed = all.filter(l => l.error);
    return {
      items: all.flatMap(l => l.items),
      loaded: all.every(l => l.loaded),
      denied: failed.length === all.length && failed.every(l => l.error?.status === 403),
      error: failed.find(l => l.error?.status !== 403)?.error?.message ?? null,
      reload: () => all.forEach(l => l.reload()),
    };
  }, [a, b, c]);
}

export interface LogQuery {
  container: string;
  tailLines: number;
  previous: boolean;
}

/** The query string of a pod log request. */
export function logParams(q: LogQuery): Record<string, string> {
  return { container: q.container, tailLines: String(q.tailLines), timestamps: 'false', ...(q.previous ? { previous: 'true' } : {}) };
}

/** A log of a pod of this cluster. */
export const podLog = (ns: string, pod: string, q: LogQuery): Promise<string> => ktext(`/api/v1/namespaces/${encodeURIComponent(ns)}/pods/${encodeURIComponent(pod)}/log`, logParams(q));
