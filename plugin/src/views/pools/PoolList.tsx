/* Every node pool of every hosted cluster, what needs a look first, with the quick changes in the row. */

import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import React from 'react';
import { useCloister } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { count } from '../../model/format';
import { poolPhase } from '../../model/phase';
import { plain } from '../../model/plain';
import { poolCountWords, scaleRefusal } from '../../model/poolSpec';
import { summaryRows } from '../../model/schemaForm';
import { NodePool } from '../../model/types';
import { ListProblem, Loading } from '../../shell/Gate';
import { clusterHref, createClusterHref, hrefFor, newPoolHref, poolHref, useNav } from '../../shell/nav';
import { Column, DataTable } from '../../ui/DataTable';
import { Empty, IconAction, LinkAction, Mono, Page, Panel, RLink, Toolbar } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { poolReason, providerOf, scalePool } from './actions';
import { Pick } from './controls';
import { PoolMenu } from './PoolMenu';
import { LevelChip } from './providers';

const RANK = ['err', 'warn', 'move', 'idle', 'ok'];

/** Scale is a right of the cluster's own roles too: each row asks for its cluster. */
function RowActions({ pool }: { pool: NodePool }) {
  const v = useCloister();
  const rights = useClusterRights(pool.spec.clusterName);
  const no = poolReason(pool, rights) ?? scaleRefusal(pool);
  return (
    <Box sx={{ display: 'flex', justifyContent: 'flex-end' }}>
      <IconAction icon="mdi:plus-minus-variant" label={no ?? `Change the number of nodes of ${pool.metadata.name}`} disabled={!!no} onClick={() => scalePool(v, pool)} />
      <PoolMenu pool={pool} />
    </Box>
  );
}

export function PoolList() {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const [q, setQ] = React.useState('');
  const clusters = [...new Set(v.pools.items.map(p => p.spec.clusterName))].sort();
  const only = nav.query.get('cluster') ?? undefined;
  const rows = v.pools.items.filter(p => (!only || p.spec.clusterName === only) && `${p.metadata.name} ${p.spec.clusterName} ${p.spec.provider}`.toLowerCase().includes(q.trim().toLowerCase()));
  const add = (
    <LinkAction to={newPoolHref(only ?? '')} variant="contained" icon="mdi:plus" reason={v.permissions.managePools === false ? 'Your role cannot add pools (cloister-operator)' : !v.clusters.items.length && v.clusters.loaded ? 'Create a cluster first: a pool belongs to one' : null}>
      New pool
    </LinkAction>
  );
  if (!v.pools.loaded) return <Loading label="Reading the pools…" />;
  const cols: Column<NodePool>[] = [
    { id: 'name', header: 'Pool', sort: p => p.metadata.name, cell: p => <RLink to={poolHref(p.spec.clusterName, p.metadata.name)}>{p.metadata.name}</RLink> },
    { id: 'cluster', header: 'Cluster', sort: p => p.spec.clusterName, cell: p => <RLink muted to={clusterHref(p.spec.clusterName)}>{p.spec.clusterName}</RLink> },
    {
      id: 'state',
      header: 'State',
      sort: p => RANK.indexOf(poolPhase(p).tone),
      cell: p => (
        <StateLabel tone={poolPhase(p).tone} title={plain(p.status?.message)}>
          {poolPhase(p).word}
        </StateLabel>
      ),
    },
    {
      id: 'nodes',
      header: 'Nodes',
      sort: p => p.spec.replicas ?? 1,
      cell: p => (
        <Box>
          {poolCountWords(p)}
          {p.spec.autoscaling && (
            <Box sx={{ fontSize: t.type.small, color: t.muted }}>
              follows the load, {p.spec.autoscaling.min} to {p.spec.autoscaling.max}
            </Box>
          )}
        </Box>
      ),
    },
    {
      id: 'where',
      header: 'Where',
      sort: p => p.spec.provider,
      minWidth: 760,
      cell: p => (
        <Box sx={{ display: 'flex', gap: 1, alignItems: 'center', flexWrap: 'wrap' }}>
          {providerOf(v, p)?.spec.displayName ?? p.spec.provider}
          <LevelChip level={providerOf(v, p)?.spec.isolation?.level} />
        </Box>
      ),
    },
    {
      id: 'size',
      header: 'Each node',
      minWidth: 980,
      cell: p => (
        <Box component="span" sx={{ fontSize: t.type.small }}>
          {summaryRows(providerOf(v, p)?.spec.parametersSchema, p.spec.parameters)
            .slice(0, 3)
            .map(r => `${r.label} ${r.words}`)
            .join(', ')}
        </Box>
      ),
    },
    { id: 'version', header: 'Version', sort: p => p.status?.version ?? '', minWidth: 900, cell: p => <Mono>{p.status?.version || p.spec.kubernetesVersion || '—'}</Mono> },
    { id: 'actions', header: <Box sx={{ position: 'absolute', clip: 'rect(0 0 0 0)' }}>Actions</Box>, cell: p => <RowActions pool={p} />, align: 'right', width: 96 },
  ];
  return (
    <Page title="Node pools" subtitle="Groups of equal nodes. Every hosted cluster has one or more, and each pool can run somewhere else." actions={add}>
      <ListProblem list={v.pools} what="the node pools" />
      {!v.pools.error && (
        <Panel dense>
          <Toolbar>
            <TextField size="small" label="Filter" value={q} onChange={e => setQ(e.target.value)} inputProps={{ spellCheck: false }} sx={{ minWidth: 200 }} />
            {clusters.length > 1 && (
              <Box sx={{ minWidth: 220 }}>
                <Pick label="Cluster" value={only} onChange={x => nav.push(hrefFor('pools', undefined, undefined, undefined, { cluster: x }))} empty="Every cluster" options={clusters.map(x => ({ value: x, label: x }))} />
              </Box>
            )}
            <Box sx={{ flex: 1 }} />
            <Box sx={{ fontSize: t.type.small, color: t.muted }}>{count(rows.length, 'pool')}</Box>
          </Toolbar>
          <DataTable
            label="Node pools"
            rows={rows}
            columns={cols}
            rowKey={p => `${p.metadata.namespace}/${p.metadata.name}`}
            onOpen={p => nav.push(poolHref(p.spec.clusterName, p.metadata.name))}
            initialSort={{ id: 'state', dir: 'asc' }}
            empty={
              v.pools.items.length ? (
                <Empty icon="mdi:filter-off-outline" title="No pool matches">
                  Change the words or the cluster.
                </Empty>
              ) : (
                <Empty icon="mdi:server-network" title="No node pools yet" action={v.clusters.items.length ? add : <LinkAction to={createClusterHref()}>New cluster</LinkAction>}>
                  A hosted cluster runs its workloads on the nodes of its pools.
                </Empty>
              )
            }
          />
        </Panel>
      )}
    </Page>
  );
}
