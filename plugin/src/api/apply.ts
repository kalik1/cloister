/*
 * Writes to Kubernetes objects with an optional server-side dry run first.
 * Updates are JSON Patches with a "test" for every edited field
 * (src/model/patch.ts): a concurrent change to those fields is refused, not
 * overwritten, while the operator's status writes do not get in the way.
 * Without the "before" object an update is a PUT.
 *
 * A delete names the uid of the object the person saw (a precondition): an
 * object made again under the same name meanwhile is another one, and the
 * API server refuses to delete it.
 *
 * A dry run checks the object against the CRD's schema, its rules and the
 * admission chain. What the operator finds out later (no free host, no
 * KubeVirt) is in the object's phase and conditions: the task's `until`
 * reports them.
 *
 * Secrets are written blind (writeSecretKeys): created when they do not
 * exist; when they do, a merge patch of the typed keys only. Never a PUT.
 * Cloister never lists or reads Secrets (whether one exists is asked with a
 * dry-run create, secretExists), and drops what the API answers.
 *
 * Every applied write is recorded (src/api/fresh.ts): the screens show it at
 * once, and the list of its kind is read again.
 */

import { updatePatch } from '../model/patch';
import { Obj } from '../model/types';
import { DRY_RUN, kdelete, kjsonpatch, kmerge, kpost, kput, objPath } from './client';
import { rememberWrite } from './fresh';
import { KINDS } from './resources';

export type ChangeOp = 'create' | 'update' | 'delete';

/** The plural of an object's kind: from KINDS, else the lower-case kind plus "s". */
export function pluralOf(o: Obj): string {
  const known = (KINDS as Record<string, { plural: string }>)[o.kind ?? ''];
  if (known) return known.plural;
  const k = (o.kind ?? '').toLowerCase();
  if (k.endsWith('y')) return `${k.slice(0, -1)}ies`;
  if (k.endsWith('s')) return `${k}es`;
  return `${k}s`;
}

/** Path of the object (or of its collection for create). */
export function pathOf(o: Obj, collection = false): string {
  return objPath(o.apiVersion ?? 'v1', pluralOf(o), collection ? undefined : o.metadata.name, o.metadata.namespace);
}

export async function applyChange(op: ChangeOp, obj: Obj, dryRun = false, before?: Obj | null): Promise<Obj | unknown> {
  const r = await write(op, obj, dryRun, before);
  if (!dryRun && r !== NOTHING) rememberWrite(op === 'delete' ? null : r && typeof r === 'object' && (r as Obj).metadata ? (r as Obj) : null, op === 'delete' ? before ?? obj : obj, op === 'delete');
  return r === NOTHING ? obj : r;
}

/** An update that changes nothing is not sent. */
const NOTHING = Symbol('nothing');

async function write(op: ChangeOp, obj: Obj, dryRun: boolean, before?: Obj | null): Promise<unknown> {
  const q = dryRun ? { ...DRY_RUN } : undefined;
  // A Secret is never PUT: created, or its keys merged (writeSecretKeys).
  if (obj.kind === 'Secret' && op !== 'delete') {
    await writeSecretKeys(obj, dryRun);
    return NOTHING;
  }
  if (op === 'create') return kpost(pathOf(obj, true), obj, q);
  if (op === 'update') {
    if (!before) return kput(pathOf(obj), obj, q);
    const ops = updatePatch(before, obj);
    if (!ops.length) return NOTHING;
    try {
      return await kjsonpatch(pathOf(obj), ops, q);
    } catch (e) {
      const err = e as { status?: number; message?: string };
      // A failed "test" is a bare 422 (schema errors name the field instead).
      if (err.status === 422 && /rejected our request due to an error in our request/i.test(err.message ?? '')) {
        const x = new Error('Changed meanwhile - someone changed these fields since this page read them: reload and try again') as Error & { status?: number };
        x.status = 409;
        throw x;
      }
      throw e;
    }
  }
  const uid = obj.metadata.uid;
  try {
    return await kdelete(pathOf(obj), uid ? deleteOnly(uid) : undefined, q);
  } catch (e) {
    const err = e as { status?: number; message?: string };
    if (uid && err.status === 409 && /precondition/i.test(err.message ?? '')) {
      const x = new Error(`Conflict - ${obj.kind ?? 'The object'} ${obj.metadata.name} was deleted and made again since this page read it. The one there now is another object: nothing was deleted. Look at it, then delete it if you still mean to`) as Error & { status?: number };
      x.status = 409;
      throw x;
    }
    throw e;
  }
}

/** DeleteOptions that delete the object with this uid and no other of its name. */
export const deleteOnly = (uid: string) => ({ kind: 'DeleteOptions', apiVersion: 'v1', preconditions: { uid } });

/** The Secret as Cloister sends it: v1, no resourceVersion. */
function secretBody(secret: Obj): Obj {
  return { ...secret, apiVersion: 'v1', kind: 'Secret', metadata: { ...secret.metadata, resourceVersion: undefined } };
}

/** The merge patch that writes a Secret's keys and nothing else (its other keys, labels and owners stay). */
export function secretKeysPatch(secret: Obj): { stringData?: Record<string, string>; data?: Record<string, string> } {
  const s = secret as Obj & { stringData?: Record<string, string>; data?: Record<string, string> };
  return { ...(s.stringData ? { stringData: s.stringData } : {}), ...(s.data ? { data: s.data } : {}) };
}

/** The keys a Secret write sets. */
export const secretKeys = (secret: Obj): string[] => Object.keys({ ...(secret as any).data, ...(secret as any).stringData });

/**
 * Whether a Secret exists, without reading it: a dry-run create of an empty
 * Secret of that name (409: it exists; nothing is stored). null when the API
 * server does not say (a role that may not create Secrets there).
 */
export async function secretExists(name: string, namespace: string): Promise<boolean | null> {
  const body: Obj = { apiVersion: 'v1', kind: 'Secret', metadata: { name, namespace } };
  try {
    await kpost(pathOf(body, true), body, { ...DRY_RUN });
    return false;
  } catch (e) {
    return (e as { status?: number }).status === 409 ? true : null;
  }
}

/**
 * Writes a Secret's keys, blind: creates the Secret, or, when it exists
 * (`exists`, or the create answers 409), sends a merge patch of those keys
 * only. Never a PUT. The answer is dropped: no credential reaches a view or
 * the activity log.
 */
export async function writeSecretKeys(secret: Obj, dryRun = false, exists?: boolean | null): Promise<'created' | 'replaced'> {
  const q = dryRun ? { ...DRY_RUN } : undefined;
  const body = secretBody(secret);
  if (exists !== true) {
    try {
      await kpost(pathOf(body, true), body, q);
      return 'created';
    } catch (e) {
      if ((e as { status?: number }).status !== 409) throw e;
    }
  }
  await kmerge(pathOf(body), secretKeysPatch(body), q);
  return 'replaced';
}
