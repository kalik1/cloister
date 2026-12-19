/*
 * Whether k4all runs this cluster (discovery serves its API group), and how
 * far it is with installing Cloister. Cloister only gives hints and links
 * there (shell/nav.ts k4allAddonUrl); it never needs k4all.
 */

import { K4allPart, k4allParts } from '../model/k4allInstall';
import { kget } from './client';
import { DiscoveryRead, useApiGroupServed } from './discovery';

const K4ALL_GROUP = 'k4all.magesgate.com';

/** Discovery is open to every authenticated user: 200 when the group exists, and a 403 says so too. */
const k4allAnswer: DiscoveryRead = status => status === 200 || status === 403;

/** k4all runs the current cluster; false until discovery answers. */
export function useK4all(): boolean {
  return useApiGroupServed(K4ALL_GROUP, k4allAnswer) === true;
}

/** The parts k4all is installing Cloister with; null when it is not, or the role may not read it. Rejects when the API server did not answer. `begun`: see k4allParts. */
export async function k4allInstalls(begun: boolean): Promise<K4allPart[] | null> {
  const read = (path: string) => kget(`/apis/${K4ALL_GROUP}/v1alpha1/${path}`);
  try {
    // The one object of each kind k4all has. The release is large: it is read only while the feature is on.
    const config = await read('clusterconfigs/k4all-cluster-config');
    if (!config.spec?.features?.cloister?.enabled) return null;
    const release = await read('releasemanifests/k4all');
    return k4allParts('cloister', config, release, begun);
  } catch (e: any) {
    if ([403, 404].includes(Number(e?.status))) return null;
    throw e;
  }
}
