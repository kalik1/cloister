import { checkUntil, Lookup, resolveTasks, Task, TaskStore, Until } from './tasks';
import { Obj } from './types';

const obj = (status: any): Obj => ({ metadata: { name: 'demo' }, status });
const get =
  (o: Obj | null | undefined): Lookup =>
  () =>
    o;
const ready: Until = { type: 'phase', kind: 'HostedCluster', name: 'demo', done: ['Ready'], warn: ['Degraded'], failed: ['Failed'] };
const run: Until = { type: 'run', kind: 'HostedCluster', name: 'demo', path: 'status.etcd.restore', stamp: 'startedAt', before: 'old', annotation: 'ask' };

describe('when an operation is over', () => {
  it.each([
    ['done', ready, obj({ phase: 'Ready', message: 'Ready.' }), { status: 'done', message: 'Ready.', progress: 100 }],
    ['done with a problem', ready, obj({ phase: 'Degraded' }), { status: 'warning', message: 'Degraded' }],
    ['failed, with the condition that says why', ready, obj({ phase: 'Failed', conditions: [{ status: 'False', message: 'No address.' }] }), { status: 'failed', message: 'No address.' }],
    ['on its way', ready, obj({ phase: 'Provisioning' }), { status: 'running', message: 'Provisioning', progress: undefined }],
    ['Ready from before the change does not count', { ...ready, generation: 3 }, obj({ phase: 'Ready', observedGeneration: 2 }), { status: 'running', message: 'Waiting for Cloister to see the change' }],
    ['a list that cannot be read says nothing', ready, undefined, null],
    ['not there yet', ready, null, null],
    ['deleted', { type: 'gone', kind: 'HostedCluster', name: 'demo' }, null, { status: 'done', message: 'Deleted' }],
    ['a field holds its value', { type: 'field', kind: 'HostedCluster', name: 'demo', path: 'status.version', value: 'v1.34.3' }, obj({ version: 'v1.34.3' }), { status: 'done', message: 'version is v1.34.3' }],
    ['a run that Cloister has not seen', run, obj({ etcd: { restore: { startedAt: 'old', result: 'Succeeded' } } }), { status: 'running', message: 'Waiting for Cloister to see the request' }],
    ['a run that goes on', run, obj({ etcd: { restore: { startedAt: 'new', result: 'Running', message: 'Writing' } } }), { status: 'running', message: 'Writing' }],
    ['a run that failed', run, obj({ etcd: { restore: { startedAt: 'new', result: 'Failed' } } }), { status: 'failed', message: 'It failed' }],
    ['a run that worked', run, obj({ etcd: { restore: { startedAt: 'new', result: 'Succeeded', message: 'Back' } } }), { status: 'done', message: 'Back' }],
  ] as [string, Until, Obj | null | undefined, unknown][])('%s', (_n, u, o, want) => expect(checkUntil(u, get(o), 1000)).toEqual(want));

  it('a run is refused when its annotation is gone and no run began', () => {
    expect(checkUntil(run, get(obj({})), 20_000)?.status).toBe('failed');
    expect(checkUntil(run, get({ metadata: { name: 'demo', annotations: { ask: 'x' } }, status: {} }), 20_000)?.status).toBe('running');
  });

  it('an object that stays missing failed; one that takes too long is not confirmed', () => {
    expect(checkUntil(ready, get(null), 60_000)?.status).toBe('failed');
    const t: Task = { id: '1', title: 'x', status: 'running', started: 0, until: ready, timeoutMs: 1000 };
    expect(resolveTasks([t], get(obj({ phase: 'Provisioning' })), 2000)[0].patch).toEqual({ status: 'warning', message: 'Not confirmed yet (Provisioning)' });
    expect(resolveTasks([{ ...t, status: 'done' }], get(null), 2000)).toEqual([]);
  });
});

describe('the list kept in the browser', () => {
  it('is per cluster, and says when a page closed before the answer', () => {
    const kept = new Map<string, string>();
    const storage = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) };
    const a = new TaskStore(storage);
    a.useCluster('lab');
    a.add({ title: 'No wait' });
    a.add({ title: 'Waits', until: ready });
    const b = new TaskStore(storage);
    b.useCluster('lab');
    expect(b.getSnapshot().map(t => `${t.title}: ${t.status}`)).toEqual(['Waits: running', 'No wait: warning']);
    b.clearFinished();
    expect(b.running()).toHaveLength(1);
    b.useCluster('other');
    expect(b.getSnapshot()).toEqual([]);
  });
});
