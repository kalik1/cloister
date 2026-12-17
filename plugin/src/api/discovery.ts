/*
 * API group discovery: whether the current cluster serves a group
 * (GET /apis/<group>), asked once per cluster and group. Each caller says
 * how to read the answer; an answer read as unknown (null) is not kept, so
 * the next caller asks again.
 */

import React from 'react';
import { currentCluster, kreq } from './client';

/** Reads discovery's answer from its HTTP status: 200 when the group is served, else the error's (0 without one). */
export type DiscoveryRead = (status: number) => boolean | null;

/** 200: served; 404: not; anything else (a 403, a timeout) is unknown. */
export const servedOrNot: DiscoveryRead = status => (status === 200 ? true : status === 404 ? false : null);

const cache = new Map<string, Promise<boolean | null>>();

/** Whether the current cluster serves `group`, as `read` takes the answer; kept for the session unless unknown. */
export function apiGroupServed(group: string, read: DiscoveryRead = servedOrNot): Promise<boolean | null> {
  const key = `${currentCluster()}\n${group}`;
  let p = cache.get(key);
  if (!p) {
    p = kreq(`/apis/${group}`)
      .then(
        () => read(200),
        (e: any) => read(Number(e?.status) || 0)
      )
      .then(v => {
        if (v === null) cache.delete(key);
        return v;
      });
    cache.set(key, p);
  }
  return p;
}

/** Whether the current cluster serves `group`; null until discovery answers, or when it cannot tell. `read`: a module-level function. */
export function useApiGroupServed(group: string, read: DiscoveryRead = servedOrNot): boolean | null {
  const [on, setOn] = React.useState<boolean | null>(null);
  const cluster = currentCluster();
  React.useEffect(() => {
    let alive = true;
    apiGroupServed(group, read).then(v => alive && setOn(v));
    return () => {
      alive = false;
    };
  }, [cluster, group, read]);
  return on;
}
