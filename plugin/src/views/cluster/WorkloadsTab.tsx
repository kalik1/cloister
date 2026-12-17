/*
 * Workloads: what runs in the hosted cluster, read only, through the
 * gateway: workloads, pods with their logs, Services, namespaces, events.
 * The part is in the URL; the words and the namespace are shared by all.
 */

import Autocomplete from '@mui/material/Autocomplete';
import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import React from 'react';
import { useCloister } from '../../api/context';
import { gatewayErrorWords, HostedList, hostedLog, useHostedList } from '../../api/gateway';
import { useClusterRights } from '../../api/permissions';
import { logParams } from '../../api/podData';
import { cores } from '../../model/capacity';
import { bytes, count } from '../../model/format';
import { Obj } from '../../model/types';
import { matches, ownWorkloads, podsSentence, podState, serviceAddresses, usesOf, WORKLOAD_PATHS, WorkloadRow, workloadRow } from '../../model/workloads';
import { GatewayNotice, Loading, useGatewayReason } from '../../shell/Gate';
import { clusterHref } from '../../shell/nav';
import { Column, DataTable } from '../../ui/DataTable';
import { openDialog } from '../../ui/dialogs';
import { EventTable } from '../../ui/EventTable';
import { Action, Empty, IconAction, Mono, Notice, Panel, RLink, Toolbar, When } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { Subtabs } from '../../ui/Subtabs';
import { useTokens } from '../../ui/useTokens';
import type { TabProps } from '.';
import { kubeconfigReason, openKubeconfig } from './kubeconfig';
import { LogDialog } from './LogDialog';

const PARTS = [
  { id: 'all', label: 'Workloads' },
  { id: 'pods', label: 'Pods' },
  { id: 'services', label: 'Services' },
  { id: 'namespaces', label: 'Namespaces' },
  { id: 'events', label: 'Events' },
] as const;
type PartId = (typeof PARTS)[number]['id'];

/** Namespaces of Kubernetes itself and of the add-ons. */
export const isSystem = (ns: string) => ns.startsWith('kube-') || ns.startsWith('calico-') || ns === 'tigera-operator' || ns === 'local-path-storage' || ns === 'metallb-system';

function ReadState({ list, what, children }: { list: HostedList; what: string; children: React.ReactNode }) {
  if (!list.loaded) return <Loading label={`Reading ${what}…`} />;
  return (
    <>
      {list.error && (
        <Box sx={{ p: 1.5 }}>
          <Notice tone={list.error.status === 403 ? 'warn' : 'err'} title={list.items.length ? `What you see of ${what} may be old` : `The ${what} cannot be read`} action={<Action onClick={list.reload}>Try again</Action>}>
            {gatewayErrorWords(list.error, what)}
          </Notice>
        </Box>
      )}
      {(!list.error || list.items.length > 0) && children}
      {list.left > 0 && <Box sx={{ p: 1.5, fontSize: 13 }}>{count(list.left, 'more object is', 'more objects are')} not shown. Use kubectl to see them all.</Box>}
    </>
  );
}

export function WorkloadsTab({ c, item, query }: TabProps) {
  const t = useTokens();
  const v = useCloister();
  const name = c.metadata.name;
  const part: PartId = PARTS.some(p => p.id === item) ? (item as PartId) : 'all';
  const [q, setQ] = React.useState(query.get('q') ?? '');
  const [ns, setNs] = React.useState<string | null>(query.get('ns'));
  const [system, setSystem] = React.useState(false);
  // A link inside the tab (a namespace, a node) brings its own filter.
  const asked = query.toString();
  React.useEffect(() => {
    const u = new URLSearchParams(asked);
    if (u.has('q')) setQ(u.get('q') ?? '');
    if (u.has('ns')) setNs(u.get('ns'));
  }, [asked]);
  const rights = useClusterRights(name);
  const gateway = useGatewayReason();
  const on = !gateway && !!c.status?.endpoint;
  const path = (p: string, when: boolean) => (on && when ? p : null);
  const namespaces = useHostedList(name, path('/api/v1/namespaces', true), 60_000);
  const pods = useHostedList(name, path('/api/v1/pods', part === 'pods' || part === 'namespaces' || part === 'all'));
  const deployments = useHostedList(name, path(WORKLOAD_PATHS.Deployment, part === 'all'));
  const sets = useHostedList(name, path(WORKLOAD_PATHS.StatefulSet, part === 'all'));
  const daemons = useHostedList(name, path(WORKLOAD_PATHS.DaemonSet, part === 'all'));
  const jobs = useHostedList(name, path(WORKLOAD_PATHS.Job, part === 'all'));
  const crons = useHostedList(name, path(WORKLOAD_PATHS.CronJob, part === 'all'));
  const services = useHostedList(name, path('/api/v1/services', part === 'services'));
  const events = useHostedList(name, path('/api/v1/events', part === 'events'));
  const metrics = useHostedList(name, path('/apis/metrics.k8s.io/v1beta1/pods', part === 'pods' && c.spec.addons?.metricsServer !== false), 30_000);
  const uses = React.useMemo(() => usesOf(metrics.items), [metrics.items]);

  if (gateway && gateway !== 'Looking for the gateway') return <GatewayNotice what="what runs in the cluster" />;
  if (!c.status?.endpoint)
    return (
      <Panel dense>
        <Empty icon="mdi:cube-outline" title="Its API server has no address yet">
          What runs in the cluster shows here once its control plane answers.
        </Empty>
      </Panel>
    );
  if (namespaces.error?.status === 403 && !namespaces.items.length && rights.look === false)
    return (
      <Notice tone="warn" icon="mdi:lock-outline" title="Your role cannot look into this cluster">
        {gatewayErrorWords(namespaces.error, 'the workloads')}
      </Notice>
    );

  const inScope = (o: Obj) => {
    const n = o.kind === 'Namespace' ? o.metadata.name : o.metadata.namespace ?? '';
    return ns ? n === ns : system || !isSystem(n);
  };
  const hiddenNote = !ns && !system;
  const nothing = (what: string) => (
    <Empty
      icon="mdi:cube-outline"
      title={q || ns ? `No ${what} match` : `No ${what} yet`}
      action={
        <>
          {hiddenNote && <Action onClick={() => setSystem(true)}>Show the parts of Kubernetes</Action>}
          {!q && !ns && (
            <Action icon="mdi:key-variant" onClick={() => openKubeconfig(c, 'admin')} reason={kubeconfigReason(c, gateway)}>
              Get a kubeconfig
            </Action>
          )}
        </>
      }
    >
      {q || ns ? 'Change the words or the namespace.' : 'Nobody has installed anything here yet. Use kubectl, Helm or Argo CD with a kubeconfig of this cluster.'}
    </Empty>
  );
  const openLog = (p: Obj) =>
    openDialog(close => <LogDialog pod={p} onClose={close} read={lq => hostedLog(name, p.metadata.namespace ?? '', p.metadata.name, logParams(lq))} />);
  const nsLink = (n: string) => <RLink muted to={clusterHref(name, 'workloads', part, { ns: n })}>{n}</RLink>;

  const body: Record<PartId, () => React.ReactNode> = {
    all: () => {
      const lists = [deployments, sets, daemons, jobs, crons];
      const rows = ownWorkloads(lists.flatMap(l => l.items).filter(inScope))
        .map(workloadRow)
        .filter(r => matches(q, r.kind, r.namespace, r.name, r.state, ...r.images));
      const cols: Column<WorkloadRow>[] = [
        { id: 'name', header: 'Name', sort: r => r.name, cell: r => <Box component="span" title={r.name}>{r.name}</Box> },
        { id: 'kind', header: 'Kind', sort: r => r.kind, cell: r => r.kind },
        { id: 'ns', header: 'Namespace', sort: r => r.namespace, cell: r => nsLink(r.namespace) },
        { id: 'state', header: 'State', sort: r => r.tone, cell: r => <StateLabel tone={r.tone}>{r.state}</StateLabel> },
        { id: 'image', header: 'Images', cell: r => <Mono title={r.images.join('\n')}>{r.images.join(', ')}</Mono>, minWidth: 900 },
        { id: 'age', header: 'Made', sort: r => r.createdAt ?? '', cell: r => <When at={r.createdAt} now={v.now} />, minWidth: 640 },
      ];
      const failed = lists.find(l => l.error) ?? deployments;
      return (
        <ReadState list={{ ...failed, items: lists.flatMap(l => l.items), loaded: lists.every(l => l.loaded), left: lists.reduce((n, l) => n + l.left, 0) }} what="workloads">
          <DataTable label="Workloads of the hosted cluster" rows={rows} columns={cols} rowKey={r => r.key} initialSort={{ id: 'ns', dir: 'asc' }} empty={nothing('workloads')} />
        </ReadState>
      );
    },
    pods: () => {
      const rows = pods.items.filter(inScope).filter(p => matches(q, p.metadata.name, p.metadata.namespace, p.spec?.nodeName, podState(p).word, p.status?.podIP));
      const cols: Column<Obj>[] = [
        { id: 'name', header: 'Pod', sort: p => p.metadata.name, cell: p => <Box component="span" title={p.metadata.name}>{p.metadata.name}</Box> },
        { id: 'ns', header: 'Namespace', sort: p => p.metadata.namespace ?? '', cell: p => nsLink(p.metadata.namespace ?? ''), minWidth: 480 },
        {
          id: 'state',
          header: 'State',
          sort: p => podState(p).word,
          cell: p => {
            const s = podState(p);
            return <StateLabel tone={s.tone} title={s.message}>{s.word}</StateLabel>;
          },
        },
        { id: 'restarts', header: 'Restarts', align: 'right', sort: p => podState(p).restarts, cell: p => podState(p).restarts || '', minWidth: 620 },
        { id: 'node', header: 'Node', sort: p => p.spec?.nodeName ?? '', cell: p => (p.spec?.nodeName ? <RLink muted to={clusterHref(name, 'nodes', p.spec.nodeName)}>{p.spec.nodeName}</RLink> : '—'), minWidth: 860 },
        ...(metrics.items.length
          ? [
              { id: 'cpu', header: 'CPUs', align: 'right' as const, sort: (p: Obj) => uses.get(`${p.metadata.namespace}/${p.metadata.name}`)?.cpu ?? 0, cell: (p: Obj) => { const u = uses.get(`${p.metadata.namespace}/${p.metadata.name}`); return u ? cores(u.cpu) : ''; }, minWidth: 960 },
              { id: 'mem', header: 'Memory', align: 'right' as const, sort: (p: Obj) => uses.get(`${p.metadata.namespace}/${p.metadata.name}`)?.memory ?? 0, cell: (p: Obj) => { const u = uses.get(`${p.metadata.namespace}/${p.metadata.name}`); return u ? bytes(u.memory) : ''; }, minWidth: 960 },
            ]
          : []),
        { id: 'age', header: 'Made', sort: p => p.metadata.creationTimestamp ?? '', cell: p => <When at={p.metadata.creationTimestamp} now={v.now} />, minWidth: 700 },
        { id: 'log', header: '', align: 'right', cell: p => <IconAction icon="mdi:text-box-outline" label={`Log of ${p.metadata.name}`} onClick={() => openLog(p)} /> },
      ];
      return (
        <ReadState list={pods} what="pods">
          <DataTable label="Pods of the hosted cluster" rows={rows} columns={cols} rowKey={p => `${p.metadata.namespace}/${p.metadata.name}`} onOpen={openLog} empty={nothing('pods')} />
        </ReadState>
      );
    },
    services: () => {
      const rows = services.items.filter(inScope).filter(s => matches(q, s.metadata.name, s.metadata.namespace, s.spec?.type, serviceAddresses(s).inside, ...serviceAddresses(s).outside));
      const cols: Column<Obj>[] = [
        { id: 'name', header: 'Service', sort: s => s.metadata.name, cell: s => s.metadata.name },
        { id: 'ns', header: 'Namespace', sort: s => s.metadata.namespace ?? '', cell: s => nsLink(s.metadata.namespace ?? '') },
        { id: 'type', header: 'Type', sort: s => s.spec?.type ?? '', cell: s => s.spec?.type ?? 'ClusterIP', minWidth: 520 },
        { id: 'in', header: 'Inside the cluster', cell: s => <Mono>{serviceAddresses(s).inside}</Mono> },
        { id: 'out', header: 'From outside', cell: s => { const o = serviceAddresses(s).outside; return o.length ? <Mono title={o.join('\n')}>{o.join(', ')}</Mono> : s.spec?.type === 'LoadBalancer' ? 'Waiting for an address' : 'Not reachable'; }, minWidth: 700 },
      ];
      return (
        <ReadState list={services} what="Services">
          <DataTable label="Services of the hosted cluster" rows={rows} columns={cols} rowKey={s => `${s.metadata.namespace}/${s.metadata.name}`} empty={nothing('Services')} />
        </ReadState>
      );
    },
    namespaces: () => {
      const rows = namespaces.items.filter(inScope).filter(n => matches(q, n.metadata.name));
      const inNs = (n: Obj) => pods.items.filter(p => p.metadata.namespace === n.metadata.name);
      const cols: Column<Obj>[] = [
        { id: 'name', header: 'Namespace', sort: n => n.metadata.name, cell: n => <RLink to={clusterHref(name, 'workloads', 'all', { ns: n.metadata.name })}>{n.metadata.name}</RLink> },
        { id: 'pods', header: 'Pods', sort: n => inNs(n).length, cell: n => (inNs(n).length ? podsSentence(inNs(n)) : 'None') },
        { id: 'age', header: 'Made', sort: n => n.metadata.creationTimestamp ?? '', cell: n => <When at={n.metadata.creationTimestamp} now={v.now} />, minWidth: 500 },
      ];
      return (
        <ReadState list={namespaces} what="namespaces">
          <DataTable label="Namespaces of the hosted cluster" rows={rows} columns={cols} rowKey={n => n.metadata.name} empty={nothing('namespaces')} />
        </ReadState>
      );
    },
    events: () => (
      <ReadState list={events} what="events">
        <EventTable events={events.items.filter(inScope)} loaded={events.loaded} now={v.now} onReload={events.reload} />
      </ReadState>
    ),
  };
  const names = namespaces.items.map(n => n.metadata.name).sort();
  return (
    <>
      <Subtabs label="What to show" current={part} items={PARTS.map(p => ({ id: p.id, label: p.label, to: clusterHref(name, 'workloads', p.id, { ns: ns ?? undefined }) }))} />
      <Panel dense>
        <Toolbar sx={{ gap: 1.5, py: 1.25 }}>
          {part !== 'events' && <TextField size="small" label="Search" value={q} onChange={e => setQ(e.target.value)} inputProps={{ spellCheck: false }} sx={{ minWidth: 200 }} />}
          {part !== 'namespaces' && (
            <Autocomplete size="small" options={names} value={ns} onChange={(_e, x) => setNs(x)} renderInput={p => <TextField {...p} label="Namespace" placeholder="All" />} sx={{ minWidth: 220 }} />
          )}
          {!ns && (
            <Action variant="text" onClick={() => setSystem(s => !s)} aria-pressed={system}>
              {system ? 'Hide the parts of Kubernetes' : 'Show the parts of Kubernetes'}
            </Action>
          )}
          <Box sx={{ flex: 1 }} />
          <Box sx={{ fontSize: t.type.small, color: t.muted }}>Read only</Box>
        </Toolbar>
        {body[part]()}
      </Panel>
    </>
  );
}
