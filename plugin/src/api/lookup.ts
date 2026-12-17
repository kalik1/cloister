/*
 * The lookup tasks resolve their `until` with (src/model/tasks.ts): the
 * live object of a kind by namespace and name, from the lists as they
 * were polled or watched. Kept apart from useCloister() so it is pure.
 */

import { Lookup } from '../model/tasks';
import { Obj } from '../model/types';

export interface Listed {
  items: Obj[];
  loaded: boolean;
  error: unknown;
}

/** undefined while a kind's list is not loaded (or failed), null when the object is not in it. */
export function lookupFrom(byKind: Map<string, Listed | undefined>): Lookup {
  return (kind, namespace, name) => {
    const l = byKind.get(kind);
    if (!l || !l.loaded || l.error) return undefined;
    return l.items.find(o => o.metadata.name === name && (!namespace || !o.metadata.namespace || o.metadata.namespace === namespace)) ?? null;
  };
}
