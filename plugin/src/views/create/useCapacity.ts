/*
 * What this cluster has left, from its nodes and the requests of all its
 * pods. The pods are read once a minute and only while a form shows it: a
 * list of every pod is the largest read of the console.
 */

import React from 'react';
import { currentCluster, kget } from '../../api/client';
import { useCloister } from '../../api/context';
import { Capacity, capacityOf } from '../../model/clusterSpecCapacity';
import { Obj } from '../../model/types';

const EVERY = 60_000;

/** null while reading; 'unknown' when the role may not see the nodes or the pods. */
export function useCapacity(): Capacity | 'unknown' | null {
  const v = useCloister();
  const cluster = currentCluster();
  const [pods, setPods] = React.useState<Obj[] | 'unknown' | null>(null);
  React.useEffect(() => {
    let alive = true;
    const read = () =>
      kget<{ items?: Obj[]; metadata?: { continue?: string } }>('/api/v1/pods', { fieldSelector: 'status.phase!=Succeeded,status.phase!=Failed', limit: '10000' }).then(
        // A cut list would show more room than there is.
        l => alive && setPods(l.metadata?.continue ? 'unknown' : l.items ?? []),
        () => alive && setPods(p => (Array.isArray(p) ? p : 'unknown'))
      );
    read();
    const id = window.setInterval(read, EVERY);
    return () => {
      alive = false;
      window.clearInterval(id);
    };
  }, [cluster]);
  const nodes = v.nodes;
  return React.useMemo(() => {
    if (pods === 'unknown' || (nodes.loaded && nodes.error)) return 'unknown';
    return pods && nodes.loaded ? capacityOf(nodes.items, pods) : null;
  }, [pods, nodes]);
}
