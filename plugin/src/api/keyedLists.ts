/*
 * The provider's lists, keyed by the Headlamp cluster. When it changes,
 * the feeds of the new one mount and report in the same commit as the
 * provider, so a reset in an effect would erase what they answered from
 * Headlamp's cache. Here a report for a new key starts a fresh set, a
 * report from a key left behind is dropped, and a set of another key reads
 * as empty.
 */

import type { Lists, ListState } from './context';

export interface KeyedLists {
  key: string;
  lists: Lists;
}

/** The lists after a feed reported; a list read again keeps what was loaded until the new answer arrives. */
export function reportList(prev: KeyedLists, key: string, current: string, name: keyof Lists, s: ListState<any>, empty: Lists): KeyedLists {
  if (key !== current) return prev;
  if (prev.key !== key) return { key, lists: { ...empty, [name]: s } };
  const p = prev.lists[name];
  if (p === s || (!s.loaded && p.loaded)) return prev;
  return { key, lists: { ...prev.lists, [name]: s } };
}

/** The lists of `key`: empty while none of its feeds has reported. */
export const listsFor = (st: KeyedLists, key: string, empty: Lists): Lists => (st.key === key ? st.lists : empty);
