/*
 * Whether k4all runs this cluster: discovery serves its API group. Cloister
 * only gives hints and links there (shell/nav.ts k4allAddonUrl); it never
 * needs k4all.
 */

import { DiscoveryRead, useApiGroupServed } from './discovery';

const K4ALL_GROUP = 'k4all.magesgate.com';

/** Discovery is open to every authenticated user: 200 when the group exists, and a 403 says so too. Every answer is kept for the session. */
const k4allAnswer: DiscoveryRead = status => status === 200 || status === 403;

/** k4all runs the current cluster; false until discovery answers. */
export function useK4all(): boolean {
  return useApiGroupServed(K4ALL_GROUP, k4allAnswer) === true;
}
