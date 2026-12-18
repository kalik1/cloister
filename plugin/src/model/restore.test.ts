// Going back to a snapshot: what the question says is lost, when it is refused, the steps, and what the rest of the console says meanwhile.

import { attention } from './attention';
import { conditionRows } from './conditions';
import { cond, CONFIG, hostedCluster, machine, nodePool, NOW } from './fixtures';
import { clusterPhase } from './phase';
import { askRestore, beforeRestore, cannotSave, restoreLeftItDown, restoreLosses, restoreRefusal, restoreSteps, snapshotWords } from './restore';
import { EtcdStatus, HostedCluster, RestoreRecord, SnapshotFile } from './types';
import { verdict } from './verdict';

const ago = (minutes: number) => new Date(NOW - minutes * 60_000).toISOString();
const file = (minutes: number, name = 'etcd-20261217T100000Z.db'): SnapshotFile => ({ name, time: ago(minutes), sizeBytes: 12_000_000 });
const record = (over: Partial<RestoreRecord> = {}): RestoreRecord => ({ snapshot: 'etcd-20261217T100000Z.db', startedAt: ago(2), result: 'Running', step: 'Writing', ...over });
const cluster = (etcd: Partial<EtcdStatus> = {}, over: Partial<HostedCluster['spec']> = {}) => hostedCluster('a', over, { etcd: { desired: 1, ready: 1, ...etcd } });
const losses = (c: HostedCluster, pools = [nodePool('a', 'w')], minutes = 120) => restoreLosses(c, pools, file(minutes), NOW).join('\n');

describe('what a restore takes away', () => {
  it('says the time that is lost, and that the old nodes stay', () => {
    const text = losses(cluster());
    expect(text).toContain('in the last 2 hours is lost');
    expect(text).toContain('connect again and keep their disks');
    expect(text).not.toContain('joined after it');
    expect(text).toContain('The present state is saved first');
  });

  it('names the nodes that joined later, and says that physical machines are installed again', () => {
    const pool = nodePool('a', 'w', { provider: 'metal', replicas: 2 }, { machines: [machine('old'), machine('new', { createdAt: ago(5), workload: 'Host/cloister-system/h1' })] });
    const text = losses(cluster(), [pool]);
    expect(text).toContain('1 node joined after it (new): it is replaced, and what is on its disk is lost. Physical machines are installed again.');
    expect(text).toContain('Nodes that were there then');
  });

  it('counts the rest when many nodes joined later, and does not speak of old ones when there are none', () => {
    const pool = nodePool('a', 'w', {}, { machines: ['a', 'b', 'c', 'd', 'e'].map(n => machine(n, { createdAt: ago(5) })) });
    const text = losses(cluster(), [pool]);
    expect(text).toContain('5 nodes joined after it (a, b, c and 2 more): they are replaced');
    expect(text).not.toContain('Nodes that were there then');
  });

  it('says that the version does not go back', () => {
    const c = cluster();
    c.status!.version = 'v1.34.3';
    c.status!.versionHistory = [{ version: 'v1.34.3', startedAt: ago(60) }];
    expect(losses(c)).toContain('before the upgrade to v1.34.3. The cluster stays at v1.34.3');
  });
});

describe('the request', () => {
  it('names the file, and gives up the present state only when etcd cannot be asked for it', () => {
    const ask = (c: HostedCluster) => askRestore(c, file(10)).metadata.annotations!['cloister.magesgate.com/restore-snapshot'];
    expect(ask(cluster())).toBe('etcd-20261217T100000Z.db');
    const down = cluster({ desired: 3, ready: 1 });
    expect(cannotSave(down)).toBe(true);
    expect(ask(down)).toBe('etcd-20261217T100000Z.db without-saving');
    expect(losses(down)).toContain('There is no way back');
  });

  it('after a restore that stopped half way the state before it is safe already', () => {
    const c = cluster({ ready: 0, restore: record({ result: 'Failed', step: undefined }) });
    expect([restoreLeftItDown(c), cannotSave(c)]).toEqual([true, false]);
    expect(losses(c)).toContain('is saved as a snapshot of its own');
    expect(losses(cluster({ ready: 0, restore: record({ result: 'Failed', withoutSaving: true }) }))).toContain('was not saved');
  });

  it.each([
    ['nothing in the way', cluster(), null],
    ['paused', cluster({}, { paused: true }), 'The cluster is paused: resume it first'],
    ['one runs', cluster({ restore: record() }), 'A snapshot is being restored now'],
    ['it only starts again: another one may be what helps', cluster({ restore: record({ step: 'Starting' }) }), null],
    ['one has failed', cluster({ restore: record({ result: 'Failed' }) }), null],
  ])('%s', (_n, c, want) => expect(restoreRefusal(c)).toBe(want));
});

describe('while it runs and after', () => {
  it('shows the step it is at', () => {
    expect(restoreSteps(record()).map(s => s.state)).toEqual(['done', 'done', 'done', 'now', 'todo']);
    expect(restoreSteps(record({ step: 'Checking', withoutSaving: true })).map(s => s.state)).toEqual(['skipped', 'now', 'todo', 'todo', 'todo']);
    expect(restoreSteps(record({ result: 'Succeeded', step: undefined })).every(s => s.state === 'done')).toBe(true);
  });

  it('reads the time out of a name, also when the file is gone', () => {
    expect(snapshotWords('before-restore-20261217T100000Z.db', NOW)).toMatch(/^the snapshot of .*17.*:00/);
    expect(snapshotWords('other.db', NOW)).toBe('the snapshot other.db');
    expect(beforeRestore(file(1, 'before-restore-20261217T100000Z.db'))).toBe(true);
  });

  it('the cluster moves, and nothing looks broken', () => {
    const c = hostedCluster('a', {}, { phase: 'Restoring', etcd: { desired: 1, ready: 0, restore: record() }, conditions: [cond('EtcdReady', 'False', 'Stopped, to restore a snapshot', 'Restoring')] });
    expect(clusterPhase(c).tone).toBe('move');
    expect(conditionRows(c, NOW).find(r => r.type === 'EtcdReady')!.tone).toBe('move');
    expect(verdict([c])).toBe('a is going back to a snapshot.');
  });

  it.each([
    ['stopped half way', { ready: 0, restore: record({ result: 'Failed', message: 'why', completedAt: ago(1) }) }, 'err', 'a is stopped: a snapshot could not be restored'],
    ['failed, and it runs as before', { restore: record({ result: 'Failed', message: 'why', completedAt: ago(1) }) }, 'warn', 'A snapshot of a was not restored'],
  ] as [string, Partial<EtcdStatus>, string, string][])('needs attention: %s', (_n, etcd, tone, title) => {
    const found = attention({ now: NOW, clusters: [cluster(etcd)], pools: [], providers: [], hosts: [], media: [], config: CONFIG }).find(a => a.key === 'a/restore')!;
    expect([found.tone, found.title, found.detail]).toEqual([tone, title, 'why']);
  });

  it('an old failure is forgotten', () => {
    const c = cluster({ restore: record({ result: 'Failed', completedAt: ago(60 * 48) }) });
    expect(attention({ now: NOW, clusters: [c], pools: [], providers: [], hosts: [], media: [], config: CONFIG }).some(a => a.key === 'a/restore')).toBe(false);
  });
});
