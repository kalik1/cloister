/*
 * The networks a node VM can join besides the pod network: Multus'
 * NetworkAttachmentDefinitions, as "<namespace>/<name>". Read once when a
 * form needs them: they change rarely, and most clusters have none.
 */

import React from 'react';
import { currentCluster, kget } from '../../api/client';
import { Obj } from '../../model/types';

export interface Networks {
  state: 'loading' | 'some' | 'none' | 'denied';
  names: string[];
}

export function useNetworks(): Networks {
  const [st, setSt] = React.useState<Networks>({ state: 'loading', names: [] });
  const cluster = currentCluster();
  React.useEffect(() => {
    let alive = true;
    kget<{ items?: Obj[] }>('/apis/k8s.cni.cncf.io/v1/network-attachment-definitions').then(
      l => {
        const names = (l.items ?? []).map(o => `${o.metadata.namespace}/${o.metadata.name}`).sort();
        if (alive) setSt({ state: names.length ? 'some' : 'none', names });
      },
      (e: { status?: number }) => alive && setSt({ state: e?.status === 404 ? 'none' : 'denied', names: [] })
    );
    return () => {
      alive = false;
    };
  }, [cluster]);
  return st;
}
