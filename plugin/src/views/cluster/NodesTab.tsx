/*
 * Nodes: every pool with its machines, from birth to death. A machine
 * opens a panel with its life, what it is here (the VM in Hangar, the pod,
 * the host) and what the hosted cluster says about its node.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { HostedList, useHostedList } from '../../api/gateway';
import { useClusterRights } from '../../api/permissions';
import { count, nodesOf } from '../../model/format';
import { liveNode, machineWord } from '../../model/machines';
import { poolPhase, poolSays } from '../../model/phase';
import { plain } from '../../model/plain';
import { MachineStatus, NodePool, Obj } from '../../model/types';
import { poolTarget } from '../../model/version';
import { useGatewayReason } from '../../shell/Gate';
import { clusterHref, newPoolHref, poolHref, useNav, workloadLink } from '../../shell/nav';
import { Column, DataTable } from '../../ui/DataTable';
import { Empty, LinkAction, Mono, Notice, Panel, RLink, When } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { PoolMenu } from '../pools/PoolMenu';
import { LevelChip } from '../pools/providers';
import type { TabProps } from '.';
import { MachinePanel } from './MachinePanel';

/** Nodes of the hosted cluster that no pool made: joined by hand with the join command. */
export function otherNodes(pools: NodePool[], nodes: Obj[]): Obj[] {
  const ours = new Set(pools.flatMap(p => (p.status?.machines ?? []).map(m => m.nodeName || m.name)));
  return nodes.filter(n => !ours.has(n.metadata.name));
}

function MachineTable({ cluster, pool, nodes, empty }: { cluster: string; pool: NodePool; nodes: HostedList; empty: React.ReactNode }) {
  const v = useCloister();
  const nav = useNav();
  const nodeOf = (m: MachineStatus) => nodes.items.find(n => n.metadata.name === (m.nodeName || m.name));
  const cols: Column<MachineStatus>[] = [
    { id: 'name', header: 'Node', sort: m => m.name, cell: m => <RLink to={clusterHref(cluster, 'nodes', m.name)}>{m.nodeName || m.name}</RLink> },
    {
      id: 'state',
      header: 'State',
      sort: m => machineWord(m, nodeOf(m)).word,
      cell: m => {
        const w = machineWord(m, nodeOf(m));
        return (
          <StateLabel tone={w.tone} title={plain(m.message)}>
            {w.word}
          </StateLabel>
        );
      },
    },
    { id: 'version', header: 'Version', sort: m => m.version ?? '', cell: m => m.version || '—', minWidth: 560 },
    { id: 'address', header: 'Address', sort: m => m.addresses?.[0] ?? '', cell: m => (m.addresses?.length ? <Mono>{m.addresses[0]}</Mono> : '—'), minWidth: 760 },
    {
      id: 'workload',
      header: 'Runs as',
      cell: m => {
        const w = workloadLink(m.workload);
        if (!w) return '—';
        return w.href ? <RLink to={w.href}>{w.label}</RLink> : <Mono>{w.name}</Mono>;
      },
      minWidth: 660,
    },
    { id: 'age', header: 'Made', sort: m => m.createdAt ?? '', cell: m => <When at={m.createdAt} now={v.now} />, minWidth: 460 },
  ];
  return <DataTable label={`Nodes of pool ${pool.metadata.name}`} rows={pool.status?.machines ?? []} columns={cols} rowKey={m => m.name} onOpen={m => nav.push(clusterHref(cluster, 'nodes', m.name))} empty={empty} />;
}

export function NodesTab({ c, pools, item }: TabProps) {
  const t = useTokens();
  const v = useCloister();
  const name = c.metadata.name;
  const rights = useClusterRights(name);
  const gateway = useGatewayReason();
  const nodes = useHostedList(name, gateway || !c.status?.endpoint ? null : '/api/v1/nodes');
  const add = <LinkAction to={newPoolHref(name)} icon="mdi:plus" reason={c.metadata.deletionTimestamp ? 'The cluster is being deleted' : rights.pools === false ? 'Your role cannot add pools to this cluster' : null}>Add a node pool</LinkAction>;
  const open = item ? pools.flatMap(p => (p.status?.machines ?? []).map(m => ({ p, m }))).find(x => x.m.name === item || x.m.nodeName === item) : undefined;
  const others = nodes.loaded && !nodes.error && v.pools.loaded && !v.pools.error ? otherNodes(pools, nodes.items) : [];
  if (v.pools.forbidden && !pools.length)
    return (
      <Notice tone="warn" icon="mdi:lock-outline" title="Your role cannot list the node pools of this cluster">
        Ask for a place in its access list, or for the cloister-viewer role.
      </Notice>
    );
  return (
    <>
      {open && <MachinePanel key={open.m.name} c={c} pool={open.p} m={open.m} node={nodes.items.find(n => n.metadata.name === (open.m.nodeName || open.m.name))} />}
      {item && !open && v.pools.loaded && (
        <Notice tone="idle" title={`Node ${item} is not there any more`} action={<LinkAction to={clusterHref(name, 'nodes')}>Close</LinkAction>}>
          It was replaced or removed. The nodes the pools have now are below.
        </Notice>
      )}
      <Box sx={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 1, flexWrap: 'wrap' }}>
        <Box sx={{ fontSize: t.type.body, color: t.muted }}>{pools.length ? `${count(pools.length, 'pool')}. A pool is a set of equal nodes.` : ''}</Box>
        {pools.length > 0 && add}
      </Box>
      {pools.map(p => {
        const ph = poolPhase(p);
        const provider = v.providers.items.find(x => x.metadata.name === p.spec.provider);
        const st = p.status;
        const size = p.spec.autoscaling ? `${nodesOf(st?.readyReplicas ?? 0, p.spec.replicas ?? p.spec.autoscaling.min)} ready, between ${p.spec.autoscaling.min} and ${p.spec.autoscaling.max} by the load` : `${nodesOf(st?.readyReplicas ?? 0, p.spec.replicas ?? 1)} ready`;
        return (
          <Panel
            key={p.metadata.name}
            dense
            title={<RLink to={poolHref(name, p.metadata.name)}>{p.metadata.name}</RLink>}
            actions={
              <Box sx={{ display: 'flex', alignItems: 'center', gap: 1.5, py: 0.5, flexWrap: 'wrap' }}>
                <LevelChip level={provider?.spec.isolation.level} />
                <StateLabel tone={ph.tone} title={plain(st?.message)}>
                  {ph.word}
                </StateLabel>
                <PoolMenu pool={p} />
              </Box>
            }
          >
            <Box sx={{ px: 2, py: 1, fontSize: t.type.small, color: t.muted, borderBottom: `1px solid ${t.rule}`, overflowWrap: 'anywhere' }}>
              {provider?.spec.displayName ?? p.spec.provider}, {size}, {poolTarget(p, c)}
              {p.spec.kubernetesVersion ? ' (kept at this version)' : ''}. {ph.tone !== 'ok' && poolSays(p)}
            </Box>
            <MachineTable
              cluster={name}
              pool={p}
              nodes={nodes}
              empty={
                <Empty icon="mdi:server-outline" title="No node yet">
                  {plain(st?.message) || 'The pool makes them once the control plane answers.'}
                </Empty>
              }
            />
          </Panel>
        );
      })}
      {others.length > 0 && (
        <Panel title={`Joined by hand (${others.length})`} dense>
          <Box sx={{ px: 2, py: 1, fontSize: t.type.small, color: t.muted, borderBottom: `1px solid ${t.rule}` }}>These nodes are in the cluster but no pool made them. Cloister does not repair, upgrade or remove them.</Box>
          <DataTable
            label="Nodes joined by hand"
            rows={others}
            rowKey={n => n.metadata.name}
            columns={[
              { id: 'name', header: 'Node', sort: n => n.metadata.name, cell: n => <Mono>{n.metadata.name}</Mono> },
              {
                id: 'state',
                header: 'State',
                cell: n => {
                  const live = liveNode(n);
                  return <StateLabel tone={live.ready ? (live.troubles.length ? 'warn' : 'ok') : 'err'}>{live.ready ? live.troubles[0] ?? 'Ready' : 'Not ready'}</StateLabel>;
                },
              },
              { id: 'version', header: 'Version', cell: n => n.status?.nodeInfo?.kubeletVersion ?? '—' },
              { id: 'age', header: 'Joined', cell: n => <When at={n.metadata.creationTimestamp} now={v.now} /> },
            ]}
          />
        </Panel>
      )}
      {!pools.length && v.pools.loaded && (
        <Panel dense>
          <Empty icon="mdi:server-outline" title="No node pool yet" action={add}>
            The control plane can run without nodes, but nothing else can: add a pool of virtual machines, pods or physical machines.
          </Empty>
        </Panel>
      )}
    </>
  );
}
