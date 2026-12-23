/*
 * The clusters Headlamp itself lists: this one, those of its kubeconfigs, and the
 * hosted clusters Cloister listed for it (model/headlamp.ts). Headlamp asks its own
 * backend for them every few seconds, so a cluster shows up here without a reload.
 */

import { K8s } from '@kinvolk/headlamp-plugin/lib';
import React from 'react';
import { HeadlampCluster } from '../model/headlamp';

/** Headlamp's clusters, or null while it has not told. */
export function useHeadlampClusters(): HeadlampCluster[] | null {
  const conf = K8s.useClustersConf() as Record<string, { name?: string; server?: string }> | null | undefined;
  // Headlamp hands out a new object at every render: the list changes only when its content does.
  const key = conf ? JSON.stringify(Object.entries(conf).map(([name, c]) => [c?.name ?? name, c?.server ?? ''])) : null;
  return React.useMemo(() => (key === null ? null : (JSON.parse(key) as [string, string][]).map(([name, server]) => ({ name, server }))), [key]);
}
