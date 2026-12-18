/*
 * The etcd snapshots a cluster can show: the runs that are still in the
 * control plane's namespace as Jobs, and the last one the operator noted.
 */

import { cronWords, parseCron, runsAfter } from './cron';
import { ms } from './format';
import { PhaseWord } from './phase';
import { HostedCluster, LABELS, Obj } from './types';

export interface SnapshotRun {
  name: string;
  at: number | null;
  tookMs: number | null;
  state: PhaseWord;
  message?: string;
  /** Who wanted it: the plan, a person, or a restore that saves the present state first. */
  by: 'plan' | 'person' | 'restore';
}

export const isSnapshotJob = (j: Obj) => j.metadata.labels?.[LABELS.role] === 'etcd-snapshot' || j.spec?.template?.metadata?.labels?.[LABELS.role] === 'etcd-snapshot';

/** The operator names the Job that saves the state before a restore "<cluster>-restore-<id>-save". */
const BEFORE_RESTORE = /-restore-[a-z0-9]+-save$/;

export const ASKED_BY = { plan: 'The plan', person: 'A person', restore: 'A restore, to save the state before it' } as const;

export function snapshotRuns(jobs: Obj[]): SnapshotRun[] {
  return jobs
    .filter(isSnapshotJob)
    .map((j): SnapshotRun => {
      const conds = (j.status?.conditions ?? []) as any[];
      const bad = conds.find(c => c.type === 'Failed' && c.status === 'True');
      const good = conds.find(c => c.type === 'Complete' && c.status === 'True');
      const start = ms(j.status?.startTime ?? j.metadata.creationTimestamp);
      const end = ms(j.status?.completionTime ?? bad?.lastTransitionTime);
      return {
        name: j.metadata.name,
        at: start,
        tookMs: start !== null && end !== null ? end - start : null,
        state: bad ? { tone: 'err', word: 'Failed' } : good ? { tone: 'ok', word: 'Saved' } : { tone: 'move', word: 'Running' },
        message: bad?.message,
        by: j.metadata.ownerReferences?.some(r => r.kind === 'CronJob') ? 'plan' : BEFORE_RESTORE.test(j.metadata.name) ? 'restore' : 'person',
      };
    })
    .sort((a, b) => (b.at ?? 0) - (a.at ?? 0));
}

export interface SnapshotPlan {
  words: string;
  /** The next runs (the plan is in UTC, as the operator's CronJob runs it). */
  next: number[];
}

export function snapshotPlan(c: HostedCluster, now: number): SnapshotPlan | null {
  const s = c.spec.etcd?.snapshots;
  if (!s?.enabled) return null;
  const p = parseCron(s.schedule ?? '0 */6 * * *');
  if (!p.ok) return { words: s.schedule ?? '', next: [] };
  return { words: cronWords(p.cron), next: c.spec.paused ? [] : runsAfter(p.cron, now, 3) };
}
