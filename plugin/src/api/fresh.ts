/*
 * What Cloister just wrote, shown at once: one mechanism for every screen.
 *
 * Some lists are polled (every 10 to 60 seconds) through Headlamp's query
 * cache, which answers a remounted list from memory for 3 minutes: after
 * Pause or Save the page would show the old state until the next poll. So every write (applyChange in src/api/apply.ts, which the
 * change preview calls) does two things here:
 *
 * - it records what the API server answered (or that the object was
 *   deleted), and useCloister() lays it over the list of its kind until the
 *   list holds the same or a newer resourceVersion (a deleted object: until
 *   the list no longer holds it), for 3 minutes at most;
 * - it asks for that kind's list again: useCloister()'s polled feeds put the
 *   counter of their kind in the list's query, a new query that Headlamp
 *   fetches at once (the API server ignores the extra parameter).
 *
 * refresh() (the top bar's "Read everything again") bumps every kind.
 * Secrets are never recorded. Tasks do not see the overlay: they wait for
 * the cluster's own answer (useCloister().get reads the lists as polled).
 */

import React from 'react';
import { Obj } from '../model/types';

interface Entry {
  kind: string;
  namespace?: string;
  name: string;
  /** The object as the API server answered; null when deleted. */
  obj: Obj | null;
  /** A deleted object's uid: an object listed with another uid is a new one. */
  uid?: string;
  at: number;
}

/** Longer than the slowest poll (60 s): normally the refetch right after the write clears an entry in a second. */
export const FRESH_TTL = 3 * 60_000;
let entries: Entry[] = [];
let version = 0;
const listeners = new Set<() => void>();
const notify = () => {
  version++;
  listeners.forEach(l => l());
};

const keyOf = (kind: string, namespace: string | undefined, name: string) => `${kind}/${namespace ?? ''}/${name}`;

/* ---------------------------------------------------------------- refetch */

let all = 0;
const byKind = new Map<string, number>();

/** Asks for a kind's list again (its feed changes its query, which Headlamp fetches at once). */
export function refetchKind(kind: string) {
  byKind.set(kind, (byKind.get(kind) ?? 0) + 1);
  notify();
}

/** Asks for every list again. */
export function refetchAll() {
  all++;
  notify();
}

/** The value a polled feed of `kind` puts in its query: changes when its list must be read again. */
export function refetchKey(kind: string): string {
  const k = byKind.get(kind) ?? 0;
  return all || k ? `${all}.${k}` : '';
}

/* ----------------------------------------------------------------- writes */

/** Records a write: the API server's answer, or null with the object that was deleted. Then reads its list again. */
export function rememberWrite(answer: Obj | null, subject: Obj, deleted = false, now = Date.now()) {
  const kind = subject.kind ?? '';
  if (!kind || kind === 'Secret' || !subject.metadata?.name) return;
  const name = answer?.metadata?.name ?? subject.metadata.name;
  const namespace = answer?.metadata?.namespace ?? subject.metadata.namespace;
  const k = keyOf(kind, namespace, name);
  const entry: Entry = { kind, namespace, name, obj: deleted ? null : { ...(answer ?? subject), kind }, uid: deleted ? subject.metadata.uid : undefined, at: now };
  entries = [...entries.filter(e => keyOf(e.kind, e.namespace, e.name) !== k && now - e.at < FRESH_TTL), entry];
  byKind.set(kind, (byKind.get(kind) ?? 0) + 1);
  notify();
}

export function subscribeFresh(l: () => void): () => void {
  listeners.add(l);
  return () => listeners.delete(l);
}

export const freshVersion = () => version;

/** Re-renders on every recorded write and refetch request. */
export function useFreshVersion(): number {
  return React.useSyncExternalStore(subscribeFresh, freshVersion);
}

const rv = (o: Obj | null | undefined) => {
  const v = o?.metadata?.resourceVersion;
  return v && /^\d+$/.test(v) ? Number(v) : null;
};

/**
 * A list with the recent writes of its kind laid over it (pure: `now`
 * decides what expired). `namespace`: the list's namespace, for a
 * namespaced feed (writes elsewhere are not its objects).
 */
export function freshen<T extends Obj>(kind: string, items: T[], now = Date.now(), namespace?: string): T[] {
  const mine = entries.filter(e => e.kind === kind && now - e.at < FRESH_TTL && (namespace === undefined || (e.namespace ?? '') === namespace));
  if (!mine.length) return items;
  let out = items;
  for (const e of mine) {
    const i = out.findIndex(o => o.metadata.name === e.name && (o.metadata.namespace ?? '') === (e.namespace ?? ''));
    const listed = i >= 0 ? out[i] : null;
    if (e.obj === null) {
      // Deleted: hidden while the list still holds that object (one with another uid is new: shown).
      if (listed && (!e.uid || !listed.metadata.uid || listed.metadata.uid === e.uid)) out = out.filter((_, j) => j !== i);
      continue;
    }
    const a = rv(listed);
    const b = rv(e.obj);
    // The list caught up when it holds the same or a newer version.
    if (listed && a !== null && b !== null && a >= b) continue;
    out = listed ? out.map((o, j) => (j === i ? (e.obj as T) : o)) : [...out, e.obj as T];
  }
  return out;
}

/** For tests. */
export function forgetWrites() {
  entries = [];
  all = 0;
  byKind.clear();
  version++;
}
