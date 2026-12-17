/*
 * Headlamp resource classes of the kinds Cloister lists (its useList
 * watches or polls them). Views read plain JSON from useCloister(); writes
 * go through src/api/apply.ts.
 */

import { KubeObject, KubeObjectInterface } from '@kinvolk/headlamp-plugin/lib/k8s/cluster';
import { KindName, KINDS } from './resources';

type J = KubeObjectInterface & { spec?: any; status?: any };

function of(kind: KindName) {
  const k = KINDS[kind];
  return class extends KubeObject<J> {
    static kind = kind;
    static apiName = k.plural;
    static apiVersion = k.apiVersion;
    static isNamespaced = k.namespaced;
  };
}

export const HostedClusterClass = of('HostedCluster');
export const NodePoolClass = of('NodePool');
export const NodeProviderClass = of('NodeProvider');
export const HostClass = of('Host');
export const BootMediaClass = of('BootMedia');
export const CloisterConfigClass = of('CloisterConfig');
