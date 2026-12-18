/*
 * Going back to an etcd snapshot: the files with their time and size, the
 * question that says what is lost, the steps while it runs, and how the
 * last one ended. src/model/restore.ts knows the facts.
 */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import CircularProgress from '@mui/material/CircularProgress';
import React from 'react';
import { useCloister } from '../../api/context';
import { ClusterRights } from '../../api/permissions';
import { useClusterEvents } from '../../api/podData';
import { bytes, dateTime, ms, upperFirst } from '../../model/format';
import { namespacesOf, titleOf } from '../../model/names';
import { askRestore, asSentence, beforeRestore, cannotSave, restoreEndedAt, restoreLeftItDown, restoreLosses, restoreRefusal, restoreRuns, restoreSteps, snapshotWords, stoppedByRestore } from '../../model/restore';
import { ANNOTATIONS, HostedCluster, NodePool, SnapshotFile } from '../../model/types';
import { eventRows } from '../../model/workloads';
import { previewChange } from '../../ui/ChangeDialog';
import { DataTable } from '../../ui/DataTable';
import { Action, Empty, Mono, Notice, Panel, When } from '../../ui/kit';
import { STATE } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';
import { editReason } from './actions';

/** Why "Restore" is off, or null. It needs the right to administer the cluster, as its settings do. */
export const restoreReason = (c: HostedCluster, rights: Pick<ClusterRights, 'edit'>): string | null => editReason(c, rights) ?? restoreRefusal(c);

export function restoreSnapshot(c: HostedCluster, pools: NodePool[], f: SnapshotFile, now: number) {
  return previewChange({
    title: `Restore ${titleOf(c)} to ${dateTime(ms(f.time), now)}`,
    op: 'update',
    before: c,
    after: askRestore(c, f),
    danger: true,
    action: 'Restore',
    typeToConfirm: c.metadata.name,
    warning: cannotSave(c) ? `The whole cluster goes back to ${snapshotWords(f.name, now)}, and this cannot be undone.` : `The whole cluster goes back to ${snapshotWords(f.name, now)}.`,
    consequences: restoreLosses(c, pools, f, now),
    until: { type: 'run', kind: 'HostedCluster', name: c.metadata.name, path: 'status.etcd.restore', stamp: 'startedAt', before: c.status?.etcd?.restore?.startedAt, annotation: ANNOTATIONS.restoreSnapshot },
  });
}

const DAY = 86_400_000;

const REFUSED = 'RestoreRefused';
const RECENT = 15 * 60_000;

/** A request the operator did not take leaves no record, only an event: without it the click would seem to do nothing. */
function Refused({ c }: { c: HostedCluster }) {
  const v = useCloister();
  const ns = namespacesOf(c);
  const e = eventRows(useClusterEvents(c.metadata.name, ns.cp, ns.nodes).items).find(x => x.reason === REFUSED);
  const since = ms(c.status?.etcd?.restore?.startedAt) ?? 0;
  if (!e?.at || v.now - e.at > RECENT || e.at < since) return null;
  return (
    <Notice tone="warn" title="The last restore was refused">
      <p>{e.message}</p>
      <When at={e.at} now={v.now} />
    </Notice>
  );
}

export function RestorePanel({ c }: { c: HostedCluster }) {
  return (
    <>
      <Refused c={c} />
      <LastRestore c={c} />
    </>
  );
}

/** The restore that runs, step by step; one that failed, with the way out; one that worked, for a day. */
function LastRestore({ c }: { c: HostedCluster }) {
  const t = useTokens();
  const v = useCloister();
  const r = c.status?.etcd?.restore;
  if (!r) return null;
  const what = snapshotWords(r.snapshot, v.now);
  if (r.result === 'Failed')
    return (
      <Notice tone={restoreLeftItDown(c) ? 'err' : 'warn'} title={stoppedByRestore(r) ? `${titleOf(c)} is stopped: ${what} could not be written` : `${upperFirst(what)} was not restored`}>
        <p>{r.message}</p>
        {restoreEndedAt(r) && <p>It ended at the step "{restoreEndedAt(r)}".</p>}
        <When at={r.completedAt} now={v.now} />
      </Notice>
    );
  if (r.result === 'Succeeded')
    return v.now - (ms(r.completedAt) ?? 0) < DAY ? (
      <Notice tone="ok" title={`${titleOf(c)} is back at ${what}`}>
        <p>{r.message}</p>
        <When at={r.completedAt} now={v.now} />
      </Notice>
    ) : null;
  return (
    <Panel title={`Going back to ${what}`} dense>
      <Box component="ol" aria-label="Steps of the restore" sx={{ listStyle: 'none', m: 0, p: 0 }}>
        {restoreSteps(r).map((s, i) => (
          <Box component="li" key={s.id} aria-current={s.state === 'now' ? 'step' : undefined} sx={{ display: 'grid', gridTemplateColumns: '24px minmax(0, 1fr)', gap: 1.5, px: 2, py: 1.1, borderTop: i ? `1px solid ${t.rule}` : 'none', opacity: s.state === 'todo' || s.state === 'skipped' ? 0.7 : 1 }}>
            <Box sx={{ pt: 0.25, display: 'flex', justifyContent: 'center' }}>
              {s.state === 'now' ? <CircularProgress size={18} thickness={5} aria-hidden /> : <Icon icon={s.state === 'done' ? 'mdi:check-circle' : s.state === 'skipped' ? 'mdi:minus-circle-outline' : 'mdi:circle-outline'} width={20} style={{ color: s.state === 'done' ? STATE.ok : t.muted }} aria-hidden />}
            </Box>
            <Box>
              <Box sx={{ fontSize: t.type.body, fontWeight: 600 }}>{s.title}</Box>
              <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '75ch' }}>{s.text}</Box>
            </Box>
          </Box>
        ))}
      </Box>
      <Box role="status" sx={{ px: 2, py: 1, fontSize: t.type.small, color: t.muted, borderTop: `1px solid ${t.rule}` }}>
        {asSentence(r.message)} Started <When at={r.startedAt} now={v.now} />.
      </Box>
    </Panel>
  );
}

export function SnapshotFiles({ c, pools, rights, take }: { c: HostedCluster; pools: NodePool[]; rights: ClusterRights; take: React.ReactNode }) {
  const t = useTokens();
  const v = useCloister();
  const files = c.status?.etcd?.snapshots ?? [];
  const no = restoreReason(c, rights);
  return (
    <Panel title={files.length ? `Snapshots (${files.length})` : 'Snapshots'} dense actions={take}>
      <DataTable
        label="Snapshots"
        rows={files}
        rowKey={f => f.name}
        initialSort={{ id: 'time', dir: 'desc' }}
        columns={[
          { id: 'time', header: 'Taken', sort: f => ms(f.time) ?? 0, cell: f => <span title={f.name}>{dateTime(ms(f.time), v.now)}</span> },
          { id: 'age', header: 'Age', cell: f => <When at={f.time} now={v.now} />, minWidth: 420 },
          { id: 'kind', header: 'Kind', sort: f => String(beforeRestore(f)), cell: f => (beforeRestore(f) ? 'The state before a restore' : 'Planned, or taken by a person'), minWidth: 640 },
          { id: 'size', header: 'Size', align: 'right', sort: f => f.sizeBytes ?? 0, cell: f => bytes(f.sizeBytes ?? null) },
          { id: 'file', header: 'File', cell: f => <Mono muted>{f.name}</Mono>, minWidth: 900 },
          {
            id: 'do',
            header: '',
            align: 'right',
            cell: f => (
              <Action icon="mdi:backup-restore" reason={no} onClick={() => restoreSnapshot(c, pools, f, v.now)} aria-label={`Restore the snapshot of ${dateTime(ms(f.time), v.now)}`}>
                Restore
              </Action>
            ),
          },
        ]}
        empty={
          // An operator older than this console saves snapshots but does not list them: say so, instead of "none".
          c.status?.etcd?.lastSnapshot?.result === 'Succeeded' ? (
            <Empty icon="mdi:camera-outline" title="The files are not listed">
              A snapshot was saved <When at={c.status.etcd.lastSnapshot.time} now={v.now} />, but this Cloister does not say which files it keeps. Update Cloister to see them and to go back to one.
            </Empty>
          ) : (
            <Empty icon="mdi:camera-outline" title="No snapshot yet">
              {c.status?.etcd?.lastSnapshot?.result === 'Running' ? 'The first one is being taken.' : 'Each one shows here when it is saved, and the cluster can go back to it.'}
            </Empty>
          )
        }
      />
      {files.length > 0 && !restoreRuns(c) && (
        <Box sx={{ px: 2, py: 1, fontSize: t.type.small, color: t.muted, borderTop: `1px solid ${t.rule}` }}>Restoring one takes the whole cluster back to that moment. What was there before the restore is saved first.</Box>
      )}
    </Panel>
  );
}
