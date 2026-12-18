/*
 * Going back to an etcd snapshot: the files there are, what a restore
 * takes away, its steps while it runs, and how the last one ended. The
 * operator does the work (docs/restore.md); it is asked with an annotation.
 */

import { count, dateTime, listWords, ms, spanWords } from './format';
import { ANNOTATIONS, HostedCluster, NodePool, RestoreRecord, RestoreStep, SnapshotFile } from './types';
import { currentVersion } from './version';

/** The name a restore gives to the state it saves first. The operator keeps the last three. */
export const beforeRestore = (f: SnapshotFile) => f.name.startsWith('before-restore-');

export const restoreRuns = (c: HostedCluster): boolean => c.status?.etcd?.restore?.result === 'Running';

/** A restore that failed after it stopped the cluster: only another restore starts it. A failure before that leaves it as it was. */
export const stoppedByRestore = (r: RestoreRecord | undefined): boolean => r?.result === 'Failed' && (r.step === 'Stopping' || r.step === 'Writing');

/**
 * A restore failed and etcd is down: by its own failure, or because it was
 * a second try on a cluster an earlier one had stopped (that one ends at
 * Checking). The state from before is saved already, or was given up.
 */
export const restoreLeftItDown = (c: HostedCluster): boolean => c.status?.etcd?.restore?.result === 'Failed' && (stoppedByRestore(c.status.etcd.restore) || !c.status.etcd.ready);

/** etcd has no majority: its present state cannot be saved before the restore. */
export function cannotSave(c: HostedCluster): boolean {
  const e = c.status?.etcd;
  const desired = e?.desired ?? c.spec.etcd?.replicas ?? 1;
  return !restoreLeftItDown(c) && (e?.ready ?? 0) <= Math.floor(desired / 2);
}

/** What the annotation says. "without-saving" gives up the present state, and the operator refuses without it when etcd is down. */
export const restoreRequest = (c: HostedCluster, f: SnapshotFile): string => `${f.name}${cannotSave(c) ? ' without-saving' : ''}`;

export function askRestore(c: HostedCluster, f: SnapshotFile): HostedCluster {
  const after: HostedCluster = JSON.parse(JSON.stringify(c));
  after.metadata.annotations = { ...after.metadata.annotations, [ANNOTATIONS.restoreSnapshot]: restoreRequest(c, f) };
  return after;
}

/** What going back to this snapshot means, one line each: first what is lost. */
export function restoreLosses(c: HostedCluster, pools: NodePool[], f: SnapshotFile, now: number): string[] {
  const taken = ms(f.time) ?? now;
  const out = [`Everything made or changed inside the cluster in the last ${spanWords(now - taken)} is lost: Deployments, Secrets, ConfigMaps, custom resources.`];
  const later = pools.flatMap(p => (p.status?.machines ?? []).filter(m => (ms(m.createdAt) ?? 0) > taken).map(m => ({ name: m.nodeName || m.name, metal: !!m.workload?.startsWith('Host/') })));
  if (later.length) {
    const one = later.length === 1;
    const names = later.length > 4 ? `${listWords([...later.slice(0, 3).map(x => x.name), `${later.length - 3} more`])}` : listWords(later.map(x => x.name));
    out.push(`${count(later.length, 'node')} joined after it (${names}): ${one ? 'it is' : 'they are'} replaced, and what is on ${one ? 'its disk' : 'their disks'} is lost.${later.some(x => x.metal) ? ' Physical machines are installed again.' : ''}`);
  }
  if (later.length < pools.reduce((n, p) => n + (p.status?.machines?.length ?? 0), 0)) out.push('Nodes that were there then connect again and keep their disks.');
  out.push('The data in its volumes is not touched: it stays as it is now, also where the old objects expect something else.', 'Its API server is away for a minute or more. What runs on the nodes goes on.');
  const version = currentVersion(c);
  const upgraded = (c.status?.versionHistory ?? []).some(h => h.version === version && (ms(h.startedAt) ?? 0) > taken);
  if (upgraded) out.push(`It was taken before the upgrade to ${version}. The cluster stays at ${version}: only its objects go back.`);
  if (cannotSave(c)) out.push('etcd does not answer, so its present state cannot be saved first. There is no way back from this restore.');
  else if (restoreLeftItDown(c)) out.push(c.status?.etcd?.restore?.withoutSaving ? 'The state from before the restore that failed was not saved.' : 'The state from before the restore that failed is saved as a snapshot of its own.');
  else out.push('The present state is saved first, as a snapshot named "before-restore": restore that one to undo this.');
  return out;
}

/** Why a snapshot cannot be restored now, or null. The rights are the caller's to check. */
export function restoreRefusal(c: HostedCluster): string | null {
  const r = c.status?.etcd?.restore;
  if (c.spec.paused) return 'The cluster is paused: resume it first';
  // While the cluster starts again another snapshot may be asked for: this one may be what keeps it from starting.
  if (r?.result === 'Running' && r.step !== 'Starting') return 'A snapshot is being restored now';
  return null;
}

export interface RestoreStepRow {
  id: RestoreStep;
  title: string;
  text: string;
  state: 'done' | 'now' | 'todo' | 'skipped';
}

const STEPS: { id: RestoreStep; title: string; text: string }[] = [
  { id: 'Saving', title: 'Save the present state', text: 'As a snapshot of its own, to undo the restore. The cluster runs.' },
  { id: 'Checking', title: 'Check the snapshot', text: 'It is loaded apart from the cluster first. A damaged file ends the restore here, and nothing has changed.' },
  { id: 'Stopping', title: 'Stop the API server and etcd', text: 'What runs on the nodes goes on.' },
  { id: 'Writing', title: 'Write it to every etcd member', text: 'The API server is away.' },
  { id: 'Starting', title: 'Start again', text: 'The nodes connect; those the old state does not know are replaced.' },
];

/** Where a restore that failed ended, in the words of its steps, or null when the operator does not say. */
export const restoreEndedAt = (r: RestoreRecord): string | null => (r.result === 'Failed' ? STEPS.find(s => s.id === r.step)?.title ?? null : null);

/** The operator's message as a sentence: it may end in "…" or have no full stop. */
export const asSentence = (text: string | undefined): string => (!text ? '' : /[.…!?]$/.test(text.trim()) ? text.trim() : `${text.trim()}.`);

export function restoreSteps(r: RestoreRecord): RestoreStepRow[] {
  const at = STEPS.findIndex(s => s.id === r.step);
  return STEPS.map((s, i) => ({
    ...s,
    text: s.id === 'Saving' && r.withoutSaving ? 'Not done: etcd did not answer, or an earlier try had saved it.' : s.text,
    state: s.id === 'Saving' && r.withoutSaving ? 'skipped' : r.result === 'Succeeded' || i < at ? 'done' : i === at ? 'now' : 'todo',
  }));
}

/** The snapshot a restore used, in words: "the snapshot of 14 Dec 02:00". Its name holds the time (UTC), also when the file is gone. */
export function snapshotWords(name: string, now: number): string {
  const m = /-(\d{4})(\d\d)(\d\d)T(\d\d)(\d\d)(\d\d)Z\.db$/.exec(name);
  return m ? `the snapshot of ${dateTime(Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +m[6]), now)}` : `the snapshot ${name}`;
}
