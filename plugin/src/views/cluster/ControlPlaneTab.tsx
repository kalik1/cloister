/*
 * Control plane: the pods of the court here (API server, controller
 * manager, scheduler, etcd), their health, restarts and use, when the
 * certificates end, and the log of each component.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { podLog, useClaimsIn, usePodMetricsIn, usePodsIn } from '../../api/podData';
import { cores, podRequests } from '../../model/capacity';
import { certificateRows } from '../../model/certificates';
import { bytes, count, listWords } from '../../model/format';
import { namespacesOf } from '../../model/names';
import { condition, HostedCluster, LABELS, Obj } from '../../model/types';
import { podState, usesOf } from '../../model/workloads';
import { Loading } from '../../shell/Gate';
import { clusterHref, headlampUrl } from '../../shell/nav';
import { Column, DataTable } from '../../ui/DataTable';
import { openDialog } from '../../ui/dialogs';
import { Action, Columns, Empty, KV, LinkAction, Mono, Notice, Panel, RLink, When } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { containersOf } from '../../ui/PodLogs';
import { useTokens } from '../../ui/useTokens';
import type { TabProps } from '.';
import { LogDialog } from './LogDialog';

const roleOf = (p: Obj) => p.metadata.labels?.[LABELS.role] ?? '';

/** The components in a control plane pod, in the words of their own names. */
const COMPONENT: Record<string, string> = { 'kube-apiserver': 'API server', 'kube-controller-manager': 'Controller manager', 'kube-scheduler': 'Scheduler', 'konnectivity-server': 'Tunnel to the nodes (konnectivity)', etcd: 'etcd' };

function PodTable({ pods, uses, label, empty, logs, now }: { pods: Obj[]; uses: ReturnType<typeof usesOf>; label: string; empty: React.ReactNode; logs: string | null; now: number }) {
  const usage = (p: Obj) => uses.get(`${p.metadata.namespace}/${p.metadata.name}`);
  const cols: Column<Obj>[] = [
    {
      id: 'name',
      header: 'Pod',
      sort: p => p.metadata.name,
      cell: p => {
        const to = headlampUrl('Pod', { namespace: p.metadata.namespace ?? '', name: p.metadata.name });
        return to ? <RLink to={to}>{p.metadata.name}</RLink> : p.metadata.name;
      },
    },
    {
      id: 'state',
      header: 'State',
      sort: p => podState(p).word,
      cell: p => {
        const s = podState(p);
        return (
          <StateLabel tone={s.tone} title={s.message}>
            {s.word}
          </StateLabel>
        );
      },
    },
    {
      id: 'restarts',
      header: 'Restarts',
      sort: p => podState(p).restarts,
      cell: p => {
        const s = podState(p);
        return s.restarts ? (
          <>
            {s.restarts}
            {s.lastRestart !== null && <>, last <When at={s.lastRestart} now={now} /></>}
          </>
        ) : (
          'None'
        );
      },
      minWidth: 560,
    },
    { id: 'cpu', header: 'CPUs', cell: p => `${usage(p) ? `${cores(usage(p)!.cpu)} used, ` : ''}${cores(podRequests(p).cpu)} reserved`, minWidth: 720 },
    { id: 'mem', header: 'Memory', cell: p => `${usage(p) ? `${bytes(usage(p)!.memory)} used, ` : ''}${bytes(podRequests(p).memory)} reserved`, minWidth: 720 },
    { id: 'node', header: 'On', sort: p => p.spec?.nodeName ?? '', cell: p => <span title={p.spec?.nodeName}>{p.spec?.nodeName?.split('.')[0] ?? '—'}</span>, minWidth: 900 },
    {
      id: 'log',
      header: '',
      align: 'right',
      cell: p => (
        <Action icon="mdi:text-box-outline" reason={logs} onClick={() => openDialog(close => <LogDialog pod={p} onClose={close} read={q => podLog(p.metadata.namespace ?? '', p.metadata.name, q)} />)} aria-label={`Log of ${p.metadata.name}`}>
          Log
        </Action>
      ),
    },
  ];
  return <DataTable label={label} rows={pods} columns={cols} rowKey={p => p.metadata.name} empty={empty} />;
}

function CertificatesPanel({ c }: { c: HostedCluster }) {
  const t = useTokens();
  const v = useCloister();
  const rows = certificateRows(c.status?.certificates ?? [], v.now);
  return (
    <Panel title="Certificates" dense>
      {rows.length ? (
        <>
          <DataTable
            label="Certificates of the control plane"
            rows={rows}
            rowKey={r => r.name}
            initialSort={{ id: 'end', dir: 'asc' }}
            columns={[
              { id: 'name', header: 'Certificate', sort: r => r.title, cell: r => <Box component="span" title={r.name}>{r.title}</Box> },
              { id: 'end', header: 'Ends', sort: r => r.end ?? 0, cell: r => <When at={r.end} now={v.now} /> },
              { id: 'renew', header: 'Renewed', cell: r => (r.renews !== null ? <When at={r.renews} now={v.now} /> : 'Before it ends'), minWidth: 420 },
              { id: 'state', header: 'State', sort: r => r.tone, cell: r => <StateLabel tone={r.tone} title={r.message}>{r.word}</StateLabel> },
            ]}
          />
          <Box sx={{ px: 2, py: 1, fontSize: t.type.small, color: t.muted, borderTop: `1px solid ${t.rule}` }}>They are renewed on their own. The console sees the dates, never the keys.</Box>
        </>
      ) : (
        <Box sx={{ p: 2, fontSize: t.type.body, color: t.muted }}>The operator has not reported the dates of its certificates yet. They are renewed on their own.</Box>
      )}
    </Panel>
  );
}

export function ControlPlaneTab({ c }: TabProps) {
  const t = useTokens();
  const v = useCloister();
  const ns = namespacesOf(c).cp;
  const pods = usePodsIn(ns);
  const claims = useClaimsIn(ns);
  const metrics = usePodMetricsIn(v.capabilities.metrics ? ns : null);
  const uses = React.useMemo(() => usesOf(metrics.items), [metrics.items]);
  const rights = useClusterRights(c.metadata.name);
  const logs = rights.logs === false ? 'Your role cannot read the logs of its control plane' : null;
  const cp = pods.items.filter(p => roleOf(p) === 'control-plane');
  const etcd = pods.items.filter(p => roleOf(p) === 'etcd');
  const rest = pods.items.filter(p => !['control-plane', 'etcd', 'etcd-snapshot'].includes(roleOf(p)));
  const volumes = claims.items.filter(x => x.metadata.labels?.[LABELS.role] === 'etcd');
  const sizes = [...new Set(volumes.map(x => x.status?.capacity?.storage ?? x.spec?.resources?.requests?.storage).filter(Boolean))];
  const parts = [...new Set(cp.flatMap(containersOf))].map(x => COMPONENT[x]).filter(Boolean);
  const desired = c.status?.etcd?.desired ?? c.spec.etcd?.replicas ?? 1;
  const ready = c.status?.etcd?.ready ?? 0;
  const quorum = Math.floor(desired / 2) + 1;
  if (!pods.loaded) return <Loading label="Reading its control plane…" />;
  if (pods.error && !pods.items.length)
    return (
      <>
        <Notice tone="warn" icon="mdi:lock-outline" title="The pods of its control plane cannot be read">
          {pods.error.status === 403 ? `Your role cannot list the pods of ${ns}. Ask for the cloister-viewer role, or for a place in the access list of this cluster.` : pods.error.message}
        </Notice>
        <CertificatesPanel c={c} />
      </>
    );
  return (
    <>
      <Panel title="API server, controller manager, scheduler" dense>
        <Box sx={{ px: 2, py: 1, fontSize: t.type.small, color: t.muted, borderBottom: `1px solid ${t.rule}` }}>
          {condition(c, 'ControlPlaneReady')?.status === 'False' && <Box sx={{ color: t.text }}>{condition(c, 'ControlPlaneReady')?.message}</Box>}
          {parts.length ? `In each pod: ${listWords(parts)}. ` : ''}
          {(c.spec.controlPlane?.replicas ?? 1) === 1 ? 'With one replica the API server is away for a moment when its pod moves or is upgraded; what runs on the nodes keeps running.' : 'With more replicas the API server keeps answering when one pod goes away.'}
        </Box>
        <PodTable
          pods={cp}
          uses={uses}
          label="Control plane pods"
          logs={logs}
          now={v.now}
          empty={
            <Empty icon="mdi:cube-outline" title="No control plane pod yet">
              {condition(c, 'ControlPlaneReady')?.message || 'Kamaji makes them once etcd answers.'}
            </Empty>
          }
        />
      </Panel>
      <Panel title="etcd, its own database" dense>
        <Box sx={{ px: 2, py: 1.5, borderBottom: `1px solid ${t.rule}` }}>
          <KV
            labelWidth={120}
            rows={[
              ['Members', `${ready} of ${desired} ready`],
              [
                'Can lose',
                desired === 1 ? 'None: with one member, the cluster stops answering while it is away' : ready < quorum ? 'None now: fewer than half of its members are ready, so it does not accept changes' : `${count(ready - quorum, 'more member')} before it stops accepting changes`,
              ],
              ['Volumes', claims.error ? 'Your role cannot list them' : volumes.length ? `${count(volumes.length, 'volume')} of ${listWords(sizes as string[])}` : c.spec.etcd?.size ?? '—'],
              ['Snapshots', <RLink to={clusterHref(c.metadata.name, 'backups')}>{c.spec.etcd?.snapshots?.enabled ? 'On' : 'Off'}</RLink>],
            ]}
          />
        </Box>
        <PodTable
          pods={etcd}
          uses={uses}
          label="etcd pods"
          logs={logs}
          now={v.now}
          empty={
            <Empty icon="mdi:database-outline" title="No etcd pod yet">
              {condition(c, 'EtcdReady')?.message || 'It is the first thing Cloister starts for a new cluster.'}
            </Empty>
          }
        />
      </Panel>
      {rest.length > 0 && (
        <Panel title="Other parts here" dense>
          <PodTable pods={rest} uses={uses} label="Other pods" logs={logs} now={v.now} empty={null} />
        </Panel>
      )}
      <Columns min={420}>
        <CertificatesPanel c={c} />
        <Panel title="Where it is" actions={<LinkAction to={clusterHref(c.metadata.name, 'edit')}>Change its size</LinkAction>}>
          <KV
            labelWidth={150}
            rows={[
              ['Namespace', <Mono>{ns}</Mono>],
              ['Replicas', c.spec.controlPlane?.replicas ?? 1],
              ['Sign-in (OIDC)', c.spec.controlPlane?.oidc ? <Mono>{c.spec.controlPlane.oidc.issuerURL}</Mono> : 'Not set: people use the kubeconfigs of Cloister'],
              ['Other names', c.spec.controlPlane?.extraCertSANs?.length ? c.spec.controlPlane.extraCertSANs.join(', ') : 'None'],
              ['Only on nodes with', c.spec.controlPlane?.nodeSelector ? Object.entries(c.spec.controlPlane.nodeSelector).map(([k, x]) => `${k}=${x}`).join(', ') : 'Any label'],
            ]}
          />
        </Panel>
      </Columns>
    </>
  );
}
