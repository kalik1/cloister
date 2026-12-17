/*
 * Backups: the etcd snapshots, their plan, the runs still known here, and
 * what they do not cover. There is no restore button because Cloister has
 * no restore: the tab says so and how it is done by hand.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { podLog, useClaimsIn, useJobsIn, usePodsIn } from '../../api/podData';
import { count, dateTime, ms, spanWords, upperFirst } from '../../model/format';
import { namespacesOf } from '../../model/names';
import { snapshotPlan, snapshotRuns } from '../../model/snapshots';
import { LABELS, Obj } from '../../model/types';
import { clusterHref } from '../../shell/nav';
import { DataTable } from '../../ui/DataTable';
import { openDialog } from '../../ui/dialogs';
import { Action, Columns, Empty, KV, LinkAction, Mono, Notice, Panel, When } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import type { TabProps } from '.';
import { editReason, snapshotNow, snapshotReason } from './actions';
import { LogDialog } from './LogDialog';

export function BackupsTab({ c }: TabProps) {
  const t = useTokens();
  const v = useCloister();
  const name = c.metadata.name;
  const ns = namespacesOf(c).cp;
  const rights = useClusterRights(name);
  const jobs = useJobsIn(ns);
  const pods = usePodsIn(ns);
  const claims = useClaimsIn(ns);
  const runs = snapshotRuns(jobs.items);
  const plan = snapshotPlan(c, v.now);
  const s = c.spec.etcd?.snapshots;
  const last = c.status?.etcd?.lastSnapshot;
  const volume = claims.items.find(x => x.metadata.labels?.[LABELS.role] === 'etcd-snapshot');
  const podOf = (job: string): Obj | undefined => pods.items.find(p => p.metadata.labels?.['batch.kubernetes.io/job-name'] === job || p.metadata.labels?.['job-name'] === job);
  const edit = editReason(c, rights);
  return (
    <>
      {!s?.enabled && (
        <Notice tone="warn" title="etcd snapshots are off" action={<LinkAction to={clusterHref(name, 'edit')} reason={edit}>Turn them on</LinkAction>}>
          If its etcd volume is lost, everything the cluster knows is lost: every Deployment, Secret and ConfigMap.
        </Notice>
      )}
      <Columns min={380}>
        <Panel
          title="Plan"
          actions={
            <Action icon="mdi:camera-outline" onClick={() => snapshotNow(c)} reason={snapshotReason(c, rights)}>
              Take one now
            </Action>
          }
        >
          <KV
            labelWidth={130}
            rows={[
              ['Runs', plan ? upperFirst(plan.words) : 'Off'],
              plan ? ['Next', c.spec.paused ? 'Not while the cluster is paused' : plan.next.length ? <When at={plan.next[0]} now={v.now} /> : '—'] : null,
              ['Last', last ? <StateLabel wrap tone={last.result === 'Succeeded' ? 'ok' : last.result === 'Failed' ? 'err' : 'move'} title={last.message}>{last.result === 'Succeeded' ? 'Saved' : last.result === 'Failed' ? 'Failed' : 'Running'} <When at={last.time} now={v.now} /></StateLabel> : 'None yet'],
              last?.result === 'Failed' && last.message ? ['Why', last.message] : null,
              ['Keeps', s?.enabled ? `The last ${count(s.keep ?? 8, 'snapshot')}` : '—'],
              ['Volume', volume ? <>{volume.status?.capacity?.storage ?? volume.spec?.resources?.requests?.storage} on {volume.spec?.storageClassName ?? 'the default storage'}, <Mono>{volume.metadata.name}</Mono></> : s?.enabled ? 'Made with the first snapshot' : '—'],
            ]}
          />
          <Box sx={{ mt: 1.5 }}>
            <LinkAction to={clusterHref(name, 'edit')} reason={edit}>
              Change the plan
            </LinkAction>
          </Box>
        </Panel>
        <Panel title="What they cover">
          <Box component="ul" sx={{ m: 0, pl: 2.25, fontSize: t.type.body, '& li': { mb: 0.75 }, maxWidth: '70ch' }}>
            <li>Every object of the hosted cluster, as it was at that moment.</li>
            <li>Not the data in its volumes. For that, run a backup tool such as Velero inside the hosted cluster.</li>
            <li>
              They are kept on a volume next to the cluster, in <Mono>{ns}</Mono>. Deleting the cluster, or losing this cluster's storage, loses them too: copy the ones that matter to another place.
            </li>
            <li>Cloister does not restore them for you yet. A person restores one with etcdutl into a new etcd volume, with the cluster paused.</li>
          </Box>
        </Panel>
      </Columns>
      <Panel title="Runs" dense>
        {jobs.error && !jobs.items.length ? (
          <Box sx={{ p: 2, fontSize: t.type.body, color: t.muted }}>{jobs.error.status === 403 ? `Your role cannot list the Jobs of ${ns}. The last run is above.` : jobs.error.message}</Box>
        ) : (
          <>
            <DataTable
              label="Snapshot runs"
              rows={runs}
              rowKey={r => r.name}
              columns={[
                { id: 'at', header: 'Started', sort: r => r.at ?? 0, cell: r => <span title={r.name}>{dateTime(r.at, v.now)}</span> },
                { id: 'state', header: 'Result', sort: r => r.state.word, cell: r => <StateLabel tone={r.state.tone} title={r.message}>{r.state.word}</StateLabel> },
                { id: 'took', header: 'Took', cell: r => (r.tookMs !== null ? spanWords(r.tookMs) : '—'), minWidth: 480 },
                { id: 'why', header: 'Asked by', cell: r => (r.manual ? 'A person' : 'The plan'), minWidth: 560 },
                {
                  id: 'log',
                  header: '',
                  align: 'right',
                  cell: r => {
                    const p = podOf(r.name);
                    return (
                      <Action
                        icon="mdi:text-box-outline"
                        reason={rights.logs === false ? 'Your role cannot read logs there' : p ? null : 'Its pod is gone, and the log with it'}
                        onClick={() => p && openDialog(close => <LogDialog pod={p} onClose={close} read={q => podLog(ns, p.metadata.name, q)} />)}
                        aria-label={`Log of the run of ${dateTime(r.at, v.now)}`}
                      >
                        Log
                      </Action>
                    );
                  },
                },
              ]}
              initialSort={{ id: 'at', dir: 'desc' }}
              empty={
                <Empty icon="mdi:camera-outline" title={jobs.loaded ? 'No run to show' : 'Reading the runs…'}>
                  {last?.time ? `The last snapshot was ${spanWords(v.now - (ms(last.time) ?? v.now))} ago; its run was cleaned up.` : 'The first one shows here when it starts.'}
                </Empty>
              }
            />
            <Box sx={{ px: 2, py: 1, fontSize: t.type.small, color: t.muted, borderTop: `1px solid ${t.rule}` }}>Only the last runs are remembered here. The log of a run ends with the list of the snapshots on the volume.</Box>
          </>
        )}
      </Panel>
    </>
  );
}
