/*
 * What the current user may do, from SelfSubjectAccessReviews, cached per
 * cluster for a few minutes. Controls a user may not use are disabled with
 * the reason instead of failing after a click.
 */

import React from 'react';
import { cpNamespace } from '../model/names';
import { API_GROUP, GATEWAY_GROUP } from '../model/types';
import { currentCluster, kpost } from './client';

export interface Attrs {
  verb: string;
  group: string;
  resource: string;
  subresource?: string;
  namespace?: string;
  name?: string;
}

const cache = new Map<string, { at: number; p: Promise<boolean> }>();
const TTL = 5 * 60 * 1000;

export function can(a: Attrs): Promise<boolean> {
  const k = `${currentCluster()}|${a.verb}|${a.group}|${a.resource}|${a.subresource ?? ''}|${a.namespace ?? ''}|${a.name ?? ''}`;
  const hit = cache.get(k);
  if (hit && Date.now() - hit.at < TTL) return hit.p;
  const p = kpost('/apis/authorization.k8s.io/v1/selfsubjectaccessreviews', {
    apiVersion: 'authorization.k8s.io/v1',
    kind: 'SelfSubjectAccessReview',
    spec: {
      resourceAttributes: {
        verb: a.verb,
        group: a.group,
        resource: a.resource,
        subresource: a.subresource,
        namespace: a.namespace,
        name: a.name,
      },
    },
  })
    .then(r => !!r?.status?.allowed)
    // If the review itself fails, do not block: the API will refuse if it must.
    .catch(() => true);
  cache.set(k, { at: Date.now(), p });
  return p;
}

/** Forget cached answers (after a role change, or on "Check again"). */
export function clearPermissionCache() {
  cache.clear();
}

/** true/false once known; null while loading. */
export function useCanState(a: Attrs | null): boolean | null {
  const [ok, setOk] = React.useState<boolean | null>(null);
  const sig = a ? JSON.stringify(a) : '';
  React.useEffect(() => {
    if (!a) return;
    let alive = true;
    can(a).then(v => alive && setOk(v));
    return () => {
      alive = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sig]);
  return a ? ok : null;
}

export const NOT_ALLOWED = 'Your role does not allow this';

/** The reason a control is disabled, or null when allowed. */
export function denied(ok: boolean, what?: string): string | null {
  return ok ? null : what ? `Your role does not allow ${what}` : NOT_ALLOWED;
}

/** A permission on one of Cloister's own resources. */
export function cloisterAttrs(verb: string, resource: string, o: { namespace?: string; name?: string; subresource?: string } = {}): Attrs {
  return { verb, group: API_GROUP, resource, ...o };
}

/** What the user may do with one hosted cluster: its own roles (spec.access) may allow what the cluster-wide ones do not. */
export interface ClusterRights {
  /** Change its settings. An admission policy asks for an administrator of the cluster, not only for "patch". */
  edit: boolean | null;
  /** Ask for a snapshot, with an annotation: "patch" is enough. */
  ask: boolean | null;
  remove: boolean | null;
  /** Create, change and delete its NodePools. */
  pools: boolean | null;
  /** Change a pool's replicas. */
  scale: boolean | null;
  /** Read its objects through the gateway. */
  look: boolean | null;
  viewerKubeconfig: boolean | null;
  adminKubeconfig: boolean | null;
  joinToken: boolean | null;
  /** Read the logs of the control plane's pods here. */
  logs: boolean | null;
}

export function useClusterRights(name: string): ClusterRights {
  const ns = cpNamespace(name);
  const own = (verb: string) => cloisterAttrs(verb, 'hostedclusters', { name });
  const gw = (verb: string, subresource: string): Attrs => ({ verb, group: GATEWAY_GROUP, resource: 'hostedclusters', subresource, name });
  const patch = useCanState(own('patch'));
  const admin = useCanState(gw('create', 'adminkubeconfig'));
  return {
    edit: patch === false || admin === false ? false : patch && admin,
    ask: patch,
    remove: useCanState(own('delete')),
    pools: useCanState(cloisterAttrs('create', 'nodepools', { namespace: ns })),
    scale: useCanState(cloisterAttrs('patch', 'nodepools', { namespace: ns, subresource: 'scale' })),
    look: useCanState(gw('get', 'proxy')),
    viewerKubeconfig: useCanState(gw('create', 'viewerkubeconfig')),
    adminKubeconfig: admin,
    joinToken: useCanState(gw('create', 'jointoken')),
    logs: useCanState({ verb: 'get', group: '', resource: 'pods', subresource: 'log', namespace: ns }),
  };
}
