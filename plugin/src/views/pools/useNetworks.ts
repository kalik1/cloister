/*
 * What a pool can name besides the defaults: the networks a node VM can
 * join (Multus' NetworkAttachmentDefinitions, as "<namespace>/<name>") and
 * the runtime classes of this cluster. Read once when a form needs them:
 * they change rarely, and most clusters have none.
 */

import React from 'react';
import { currentCluster, kget } from '../../api/client';
import { Obj } from '../../model/types';

export interface Names {
  /** denied: they cannot be listed with this role, so a name can only be typed. */
  state: 'loading' | 'some' | 'none' | 'denied';
  names: string[];
}

function useNames(path: string, nameOf: (o: Obj) => string): Names {
  const [st, setSt] = React.useState<Names>({ state: 'loading', names: [] });
  const cluster = currentCluster();
  React.useEffect(() => {
    let alive = true;
    kget<{ items?: Obj[] }>(path).then(
      l => {
        const names = (l.items ?? []).map(nameOf).sort();
        if (alive) setSt({ state: names.length ? 'some' : 'none', names });
      },
      // 404: the kind is not installed here, so there are none.
      (e: { status?: number }) => alive && setSt({ state: e?.status === 404 ? 'none' : 'denied', names: [] })
    );
    return () => {
      alive = false;
    };
    // nameOf is one of the two constants below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cluster, path]);
  return st;
}

const fullName = (o: Obj) => `${o.metadata.namespace}/${o.metadata.name}`;
const shortName = (o: Obj) => o.metadata.name;

export const useNetworks = (): Names => useNames('/apis/k8s.cni.cncf.io/v1/network-attachment-definitions', fullName);
export const useRuntimeClasses = (): Names => useNames('/apis/node.k8s.io/v1/runtimeclasses', shortName);
