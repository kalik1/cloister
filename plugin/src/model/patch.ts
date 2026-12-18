/*
 * JSON Patch (RFC 6902) from an object before and after an edit, with a
 * "test" before every replace, remove and add: the API server applies the
 * change only if the edited fields still hold the values the user saw.
 * Unlike a PUT with the resourceVersion, an unrelated write meanwhile (the
 * operator writes a cluster's status all the time) does not make it fail; a
 * concurrent change to the same fields does.
 *
 * An "add" of a field that was not there replaces whatever is there now
 * (RFC 6902, 4.1), a whole map included. So it comes after a test that the
 * field is still missing: a test for null, which the API server's patcher
 * (evanphx/json-patch) passes for a missing member of an object that
 * exists, and fails for a member with a value.
 */

import { cleanForDiff, HIDDEN_ANNOTATIONS } from './diff';
import { Obj } from './types';

export type PatchOp =
  | { op: 'test' | 'add' | 'replace'; path: string; value: unknown }
  | { op: 'remove'; path: string };

const esc = (k: string) => k.replace(/~/g, '~0').replace(/\//g, '~1');
const isObj = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v);

export function deepEqual(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (Array.isArray(a) && Array.isArray(b)) return a.length === b.length && a.every((x, i) => deepEqual(x, b[i]));
  if (isObj(a) && isObj(b)) {
    const ka = Object.keys(a);
    const kb = Object.keys(b);
    return ka.length === kb.length && ka.every(k => Object.prototype.hasOwnProperty.call(b, k) && deepEqual(a[k], b[k]));
  }
  return false;
}

export function jsonPatch(before: unknown, after: unknown, base = ''): PatchOp[] {
  if (deepEqual(before, after)) return [];
  if (isObj(before) && isObj(after)) {
    const ops: PatchOp[] = [];
    for (const k of new Set([...Object.keys(before), ...Object.keys(after)])) {
      const p = `${base}/${esc(k)}`;
      const inB = Object.prototype.hasOwnProperty.call(before, k);
      const inA = Object.prototype.hasOwnProperty.call(after, k);
      if (inB && !inA) ops.push({ op: 'test', path: p, value: before[k] }, { op: 'remove', path: p });
      else if (!inB && inA) ops.push({ op: 'test', path: p, value: null }, { op: 'add', path: p, value: after[k] });
      else ops.push(...jsonPatch(before[k], after[k], p));
    }
    return ops;
  }
  return [
    { op: 'test', path: base, value: before },
    { op: 'replace', path: base, value: after },
  ];
}

/**
 * The JSON Patch of an update: from the object as read to the object as
 * edited, over what the change preview shows (cleanForDiff). The
 * annotations the preview hides (kubectl's last-applied copy) go back on
 * both sides with the values read: the patch never names them, and
 * annotation edits are ops on single keys, so it never replaces or removes
 * the map that holds them, and its tests match the live map.
 */
export function updatePatch(before: Obj, after: Obj): PatchOp[] {
  const b = cleanForDiff(before);
  const a = cleanForDiff(after);
  const read = before.metadata?.annotations ?? {};
  const hidden = Object.fromEntries(HIDDEN_ANNOTATIONS.filter(k => k in read).map(k => [k, read[k]]));
  if (Object.keys(hidden).length) {
    b.metadata.annotations = { ...b.metadata.annotations, ...hidden };
    a.metadata = { ...a.metadata, annotations: { ...a.metadata?.annotations, ...hidden } };
  }
  return jsonPatch(b, a);
}

const unesc = (k: string) => k.replace(/~1/g, '/').replace(/~0/g, '~');

/** `add` laid over `now`: its fields are set, the other fields of `now` stay. */
function merged(now: unknown, add: unknown): unknown {
  if (!isObj(now) || !isObj(add)) return JSON.parse(JSON.stringify(add));
  const out: Record<string, unknown> = { ...now };
  for (const [k, v] of Object.entries(add)) out[k] = merged(now[k], v);
  return out;
}

/**
 * A copy of `obj` with the add, replace and remove ops of a JSON Patch
 * applied ("test" ops are skipped). An "add" of a group onto a group that is
 * there now (made by somebody else since the edit was read) sets its fields
 * and keeps theirs: the edit added fields, it removed none.
 */
export function applyOps<T>(obj: T, ops: PatchOp[]): T {
  const root: any = JSON.parse(JSON.stringify(obj ?? {}));
  for (const o of ops) {
    if (o.op === 'test') continue;
    const keys = o.path.split('/').slice(1).map(unesc);
    if (!keys.length) continue;
    let node = root;
    for (const k of keys.slice(0, -1)) {
      if (node[k] === null || typeof node[k] !== 'object') node[k] = {};
      node = node[k];
    }
    const last = keys[keys.length - 1];
    if (o.op === 'remove') {
      if (Array.isArray(node)) node.splice(Number(last), 1);
      else delete node[last];
    } else node[last] = o.op === 'add' ? merged(node[last], o.value) : JSON.parse(JSON.stringify(o.value));
  }
  return root as T;
}

/**
 * The same edit on the object as it is now: what changed from `before` to
 * `after`, field by field over what the preview shows, applied to `live`.
 * A retry after a partial failure previews and sends this, not the stale
 * `before`.
 */
export function reapplyEdit<T extends Obj>(before: T, after: T, live: T): T {
  return applyOps(live, jsonPatch(cleanForDiff(before), cleanForDiff(after)));
}
