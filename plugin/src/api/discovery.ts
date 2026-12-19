/*
 * API group discovery: whether the current cluster serves a group
 * (GET /apis/<group>). Each caller says how to read the answer. Only "it is
 * served" is kept for the session: what is not there now may be installed a
 * minute later, so the next caller asks again, and lookAgain() makes every
 * useApiGroupServed() on screen ask too.
 */

import React from 'react';
import { currentCluster, kreq } from './client';

/** Reads discovery's answer from its HTTP status: 200 when the group is served, else the error's (0 without one). */
export type DiscoveryRead = (status: number) => boolean | null;

/** 200: served; 404: not; anything else (a 403, a timeout) is unknown. */
export const servedOrNot: DiscoveryRead = status => (status === 200 ? true : status === 404 ? false : null);

const cache = new Map<string, Promise<boolean | null>>();

/** Every useApiGroupServed() on screen. */
const listeners = new Set<() => void>();

/** Asks again about the groups on screen that were not served. */
export function lookAgain() {
  listeners.forEach(l => l());
}

/** Whether the current cluster serves `group`, as `read` takes the answer. Callers at the same time share one request; a yes is kept for the session. */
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
        if (v !== true) cache.delete(key);
        return v;
      });
    cache.set(key, p);
  }
  return p;
}

/** Whether the current cluster serves `group`; null until discovery answers, or when it cannot tell. Asked again on lookAgain(). `read`: a module-level function. */
export function useApiGroupServed(group: string, read: DiscoveryRead = servedOrNot): boolean | null {
  const [on, setOn] = React.useState<boolean | null>(null);
  const [looks, again] = React.useReducer((n: number) => n + 1, 0);
  const cluster = currentCluster();
  React.useEffect(() => {
    listeners.add(again);
    return () => void listeners.delete(again);
  }, []);
  React.useEffect(() => {
    let alive = true;
    apiGroupServed(group, read).then(v => alive && setOn(v));
    return () => {
      alive = false;
    };
  }, [cluster, group, read, looks]);
  return on;
}
