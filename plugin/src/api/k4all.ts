/*
 * Whether k4all runs this cluster: discovery serves its API group. Without
 * it, every field is the console's, whatever managedFields say
 * (src/model/ownership.ts). Cloister only gives hints and links there; it
 * never needs k4all.
 */

import { K4ALL_GROUP } from '../model/ownership';
import { apiGroupServed, DiscoveryRead, useApiGroupServed } from './discovery';

/** Discovery is open to every authenticated user: 200 when the group exists, and a 403 says so too. Every answer is kept for the session. */
const k4allAnswer: DiscoveryRead = status => status === 200 || status === 403;

/** k4all runs the current cluster. */
export function isK4all(): Promise<boolean> {
  return apiGroupServed(K4ALL_GROUP, k4allAnswer).then(v => v === true);
}

/** k4all runs the current cluster; false until discovery answers. */
export function useK4all(): boolean {
  return useApiGroupServed(K4ALL_GROUP, k4allAnswer) === true;
}
