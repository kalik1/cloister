import { applyOps, jsonPatch, PatchOp, reapplyEdit, updatePatch } from './patch';
import { Obj } from './types';

describe('updatePatch', () => {
  const before: Obj = {
    apiVersion: 'cloister.magesgate.com/v1alpha1',
    kind: 'NodePool',
    metadata: { name: 'offsite', namespace: 'cloister-demo', resourceVersion: '9', annotations: { 'kubectl.kubernetes.io/last-applied-configuration': '{}' } },
    spec: { default: false, objectStorage: { bucket: 'b' } },
    status: { phase: 'Available', lastValidationTime: '2026-12-14T10:00:00Z' },
  };

  it('tests and replaces only the edited fields, never status or the last-applied annotation', () => {
    const after = { ...before, spec: { ...before.spec, default: true }, status: { phase: 'Unavailable' } };
    expect(updatePatch(before, after)).toEqual([
      { op: 'test', path: '/spec/default', value: false },
      { op: 'replace', path: '/spec/default', value: true },
    ]);
  });

  it('adds and removes with a test before each', () => {
    expect(jsonPatch({ a: 1, b: 2 }, { a: 1, c: 3 })).toEqual([
      { op: 'test', path: '/b', value: 2 },
      { op: 'remove', path: '/b' },
      { op: 'test', path: '/c', value: null },
      { op: 'add', path: '/c', value: 3 },
    ]);
  });
});

describe('a field that was not there (an "add" replaces what is there now)', () => {
  /** What the API server does with the tests (evanphx/json-patch): a test for null passes for a missing member of an object that exists. */
  const refusedBy = (live: unknown, ops: PatchOp[]): string | null => {
    for (const o of ops) {
      if (o.op !== 'test') continue;
      const keys = o.path.split('/').slice(1).map(k => k.replace(/~1/g, '/').replace(/~0/g, '~'));
      let node: any = live;
      for (const k of keys.slice(0, -1)) node = node?.[k];
      if (node === undefined || node === null) return `${o.path}: its parent is gone`;
      const now = node[keys[keys.length - 1]];
      if (o.value === null ? now !== undefined && now !== null : JSON.stringify(now) !== JSON.stringify(o.value)) return o.path;
    }
    return null;
  };
  const cluster = (annotations?: Record<string, string>, spec: Record<string, unknown> = { kubernetesVersion: 'v1.34.2' }): Obj => ({ apiVersion: 'cloister.magesgate.com/v1alpha1', kind: 'HostedCluster', metadata: { name: 'demo', ...(annotations ? { annotations } : {}) }, spec });
  const SNAPSHOT = { 'cloister.magesgate.com/snapshot-now': '2026-12-18T10:00:00Z' };

  it('is tested to be still missing before it is added', () => {
    expect(updatePatch(cluster(), cluster(SNAPSHOT))).toEqual([
      { op: 'test', path: '/metadata/annotations', value: null },
      { op: 'add', path: '/metadata/annotations', value: SNAPSHOT },
    ]);
  });

  it.each<[string, Obj, Obj, Obj, string | null]>([
    ['the first annotation, nobody else wrote', cluster(), cluster(SNAPSHOT), cluster(), null],
    ['the first annotation, but somebody added one meanwhile: theirs would be lost', cluster(), cluster(SNAPSHOT), cluster({ theirs: 'kept' }), '/metadata/annotations'],
    ['one more annotation beside theirs', cluster({ a: '1' }), cluster({ a: '1', ...SNAPSHOT }), cluster({ a: '1', theirs: 'kept' }), null],
    ['the same annotation, written by both', cluster({ a: '1' }), cluster({ a: '1', ...SNAPSHOT }), cluster({ a: '1', 'cloister.magesgate.com/snapshot-now': 'other' }), '/metadata/annotations/cloister.magesgate.com~1snapshot-now'],
    ['a new part of the spec, made by somebody else meanwhile', cluster(), cluster(undefined, { kubernetesVersion: 'v1.34.2', isolation: { blockedCIDRs: ['10.0.0.0/8'] } }), cluster(undefined, { kubernetesVersion: 'v1.34.2', isolation: { allowSharedKernel: true } }), '/spec/isolation'],
    ['a new part of the spec, something else changed meanwhile', cluster(), cluster(undefined, { kubernetesVersion: 'v1.34.2', isolation: { blockedCIDRs: ['10.0.0.0/8'] } }), cluster(undefined, { kubernetesVersion: 'v1.34.2', paused: true }), null],
  ])('%s', (_what, before, after, live, refused) => expect(refusedBy(live, updatePatch(before, after))).toBe(refused));
});

describe('applyOps and reapplyEdit (a retry from the live object)', () => {
  it('applies add, replace and remove, skips tests', () => {
    const o = { spec: { a: 1, b: { c: 2 }, l: [1, 2] } };
    const out = applyOps(o, [
      { op: 'test', path: '/spec/a', value: 9 },
      { op: 'replace', path: '/spec/a', value: 3 },
      { op: 'add', path: '/spec/b/d~1e', value: 'x' },
      { op: 'remove', path: '/spec/b/c' },
      { op: 'replace', path: '/spec/l', value: [3] },
    ]);
    expect(out).toEqual({ spec: { a: 3, b: { 'd/e': 'x' }, l: [3] } });
    expect(o.spec.a).toBe(1);
  });

  it('the edit read on a stale object goes onto the live one: only the edited fields change', () => {
    const stale = { apiVersion: 'cloister.magesgate.com/v1alpha1', kind: 'NodePool', metadata: { name: 'old', resourceVersion: '1' }, spec: { default: true, config: { region: 'a' } } };
    const edited = { ...stale, spec: { ...stale.spec, default: false } };
    const live = { ...stale, metadata: { name: 'old', resourceVersion: '7' }, spec: { default: true, config: { region: 'b' } }, status: { phase: 'Available' } };
    const out = reapplyEdit(stale, edited, live);
    expect(out.spec).toEqual({ default: false, config: { region: 'b' } });
    expect(out.metadata.resourceVersion).toBe('7');
    expect(updatePatch(live, out)).toEqual([
      { op: 'test', path: '/spec/default', value: true },
      { op: 'replace', path: '/spec/default', value: false },
    ]);
  });

  it('a group added by the edit goes beside the one somebody else made meanwhile, it does not replace it', () => {
    const stale: Obj = { apiVersion: 'cloister.magesgate.com/v1alpha1', kind: 'HostedCluster', metadata: { name: 'demo' }, spec: { kubernetesVersion: 'v1.34.2' } };
    const edited: Obj = { ...stale, metadata: { name: 'demo', annotations: { mine: '1' } }, spec: { ...stale.spec, isolation: { blockedCIDRs: ['10.0.0.0/8'] } } };
    const live: Obj = { ...stale, metadata: { name: 'demo', annotations: { theirs: 'kept' } }, spec: { ...stale.spec, isolation: { allowSharedKernel: true } } };
    const out = reapplyEdit(stale, edited, live);
    expect(out.metadata.annotations).toEqual({ theirs: 'kept', mine: '1' });
    expect(out.spec.isolation).toEqual({ allowSharedKernel: true, blockedCIDRs: ['10.0.0.0/8'] });
    expect(updatePatch(live, out)).toEqual([
      { op: 'test', path: '/metadata/annotations/mine', value: null },
      { op: 'add', path: '/metadata/annotations/mine', value: '1' },
      { op: 'test', path: '/spec/isolation/blockedCIDRs', value: null },
      { op: 'add', path: '/spec/isolation/blockedCIDRs', value: ['10.0.0.0/8'] },
    ]);
  });
});
