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
  /**
   * Set when the objects were read one by one, not listed: whether the read
   * that would hold this object answered. Without an answer the object is
   * not known (undefined), not missing (null).
   */
  answered?: (namespace: string | undefined, name: string) => boolean;
}

/** undefined while a kind's list is not loaded (or failed, or did not ask for the object), null when the object is not in it. */
export function lookupFrom(byKind: Map<string, Listed | undefined>): Lookup {
  return (kind, namespace, name) => {
    const l = byKind.get(kind);
    if (!l || !l.loaded || l.error) return undefined;
    const found = l.items.find(o => o.metadata.name === name && (!namespace || !o.metadata.namespace || o.metadata.namespace === namespace));
    if (found) return found;
    return !l.answered || l.answered(namespace, name) ? null : undefined;
  };
}
