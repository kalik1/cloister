import { applyOps, jsonPatch, reapplyEdit, updatePatch } from './patch';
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

  it('adds and removes with a test before each removal', () => {
    expect(jsonPatch({ a: 1, b: 2 }, { a: 1, c: 3 })).toEqual([
      { op: 'test', path: '/b', value: 2 },
      { op: 'remove', path: '/b' },
      { op: 'add', path: '/c', value: 3 },
    ]);
  });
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
});
