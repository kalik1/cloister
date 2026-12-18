// The change preview's words for each step: a Secret that exists is not
// "created", its typed key is replaced (the other keys stay).

// errorText is mocked as the message itself.
vi.mock('../api/client', () => ({ DRY_RUN: { dryRun: 'All' }, errorText: (e: Error) => e.message, objPath: () => '/x' }));
vi.mock('../api/resources', () => ({ KINDS: {} }));
vi.mock('../api/tasks', () => ({ runTask: async (_o: unknown, fn: () => Promise<unknown>) => fn() }));

import { StepsRefused } from '../model/steps';
import { rebuildStep, refusedWords, stepWords, whenNamespaceExists } from './ChangeDialog';

const secret = { apiVersion: 'v1', kind: 'Secret', metadata: { name: 'demo', namespace: 'demo' }, stringData: { cloud: 'x' } };

describe('stepWords', () => {
  it('a Secret that exists: replace its key, the others stay', () => {
    expect(stepWords({ op: 'create', after: secret }, true)).toBe('replace key cloud of Secret demo (its other keys stay)');
  });

  it('a Secret that does not exist: create', () => {
    expect(stepWords({ op: 'create', after: secret }, false)).toBe('create Secret demo');
  });

  it('while asking, or when the API server does not say: both', () => {
    expect(stepWords({ op: 'create', after: secret })).toBe('create Secret demo, or replace key cloud if it exists (checking whether it exists…)');
    expect(stepWords({ op: 'create', after: secret }, null)).toBe('create Secret demo, or replace key cloud if it exists');
  });

  it('other objects: the operation and the object', () => {
    const pool = { apiVersion: 'cloister.magesgate.com/v1alpha1', kind: 'NodePool', metadata: { name: 'b', namespace: 'cloister-demo' } };
    expect(stepWords({ op: 'update', before: pool, after: pool })).toBe('change NodePool b');
    expect(stepWords({ op: 'delete', before: secret })).toBe('delete Secret demo');
  });
});

describe('a change of several objects that stops at a refused step', () => {
  const pool = (name: string, paused: boolean, rv = '1') => ({ apiVersion: 'cloister.magesgate.com/v1alpha1', kind: 'NodePool', metadata: { name, namespace: 'cloister-demo', resourceVersion: rv }, spec: { paused, provider: 'vm' } });

  it('says which step was refused, what was applied, what was undone, and what Apply again does', () => {
    const steps = [{ op: 'create' as const, after: secret }, { op: 'update' as const, before: pool('old', true), after: pool('old', false) }, { op: 'create' as const, after: pool('new', true) }];
    const f = new StepsRefused(2, Object.assign(new Error('Conflict - nodepools "new" already exists'), { status: 409 }), new Map([[0, null]]), [{ index: 1, words: 'paused: true again on old' }]);
    expect(refusedWords(f, steps, i => stepWords(steps[i], false))).toBe(
      'Step 3 of 3 (create NodePool new) was refused: Conflict - nodepools "new" already exists. Applied before it: 1 of 3 (create Secret demo). Step 2 was undone: Cloister paused: true again on old. Apply again sends the 2 remaining steps, rebuilt from the objects as they are now; the applied ones are not sent again.'
    );
  });

  it('a retry rebuilds an update from the live object; a delete of what is gone is done; creates stay', async () => {
    const live = { ...pool('old', true, '9'), spec: { paused: true, provider: 'vm', replicas: 2 } };
    const st = await rebuildStep({ op: 'update', before: pool('old', true), after: pool('old', false) }, async () => live);
    expect(st?.before).toBe(live);
    expect(st?.after?.spec).toEqual({ paused: false, provider: 'vm', replicas: 2 });
    const gone = await rebuildStep({ op: 'delete', before: pool('x', false) }, async () => {
      throw Object.assign(new Error('not found'), { status: 404 });
    });
    expect(gone).toBeNull();
    // Another object has the name now: the one the person confirmed is gone, the new one is not touched.
    const seen = { ...pool('x', false), metadata: { ...pool('x', false).metadata, uid: 'uid-seen' } };
    const other = { ...seen, metadata: { ...seen.metadata, uid: 'uid-new' } };
    expect(await rebuildStep({ op: 'delete', before: seen }, async () => other)).toBeNull();
    expect((await rebuildStep({ op: 'delete', before: seen }, async () => seen))?.before?.metadata.uid).toBe('uid-seen');
    const create = { op: 'create' as const, after: pool('new', true) };
    expect(await rebuildStep(create, async () => live)).toBe(create);
  });
});

describe('a step in a namespace that is about to exist', () => {
  const missing = Object.assign(new Error('Not Found - namespaces "cloister-demo" not found'), { status: 404 });

  it('tries again until the namespace is there', async () => {
    let n = 0;
    const waiting = vi.fn();
    const out = await whenNamespaceExists(async () => (++n < 3 ? Promise.reject(missing) : 'made'), waiting, async () => undefined);
    expect(out).toBe('made');
    expect(waiting).toHaveBeenCalledTimes(2);
  });

  it('gives up after 90 seconds with the API server\'s answer, and at once on any other error', async () => {
    let now = 0;
    const clock = () => now;
    await expect(whenNamespaceExists(() => Promise.reject(missing), () => undefined, async () => void (now += 30_000), clock)).rejects.toBe(missing);
    expect(now).toBe(90_000);
    const denied = Object.assign(new Error('Forbidden'), { status: 403 });
    await expect(whenNamespaceExists(() => Promise.reject(denied), () => undefined)).rejects.toBe(denied);
  });
});
