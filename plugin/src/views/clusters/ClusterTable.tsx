/* The clusters as a table, for people who keep many of them. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { nodesOf } from '../../model/format';
import { clusterLevel, LEVEL_WORDS, LEVELS } from '../../model/isolation';
import { titleOf } from '../../model/names';
import { clusterPhase } from '../../model/phase';
import { HostedCluster } from '../../model/types';
import { currentVersion, proposedTarget, upgradeTargets } from '../../model/version';
import { clusterHref, useNav } from '../../shell/nav';
import { Column, DataTable } from '../../ui/DataTable';
import { Mono, RLink, When } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { WallSample } from '../../ui/Plan';
import { useTokens } from '../../ui/useTokens';

export function ClusterTable({ clusters, empty }: { clusters: HostedCluster[]; empty: React.ReactNode }) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const offered = v.config?.status?.kubernetesVersions ?? [];
  const levelOf = (c: HostedCluster) => clusterLevel(c, v.pools.items.filter(p => p.spec.clusterName === c.metadata.name), v.providers.items);
  const cols: Column<HostedCluster>[] = [
    {
      id: 'name',
      header: 'Cluster',
      sort: titleOf,
      cell: c => (
        <Box>
          <RLink to={clusterHref(c.metadata.name)}>{titleOf(c)}</RLink>
          {c.spec.displayName && (
            <Box sx={{ fontSize: t.type.small, color: t.muted }}>
              <Mono>{c.metadata.name}</Mono>
            </Box>
          )}
        </Box>
      ),
    },
    { id: 'state', header: 'State', sort: c => clusterPhase(c).word, cell: c => <StateLabel tone={clusterPhase(c).tone} title={c.status?.message}>{clusterPhase(c).word}</StateLabel> },
    {
      id: 'version',
      header: 'Version',
      sort: currentVersion,
      cell: c => {
        const to = proposedTarget(upgradeTargets(currentVersion(c), offered));
        return (
          <Box component="span" title={to ? `Can be upgraded to ${to.version}` : undefined}>
            {currentVersion(c)}
            {to && <Box component="span" sx={{ color: t.muted, fontSize: t.type.small }}> {to.version} is out</Box>}
          </Box>
        );
      },
    },
    { id: 'nodes', header: 'Nodes', sort: c => c.status?.nodes?.desired ?? 0, cell: c => nodesOf(c.status?.nodes?.ready ?? 0, c.status?.nodes?.desired ?? 0) },
    {
      id: 'wall',
      header: 'Separated by',
      sort: c => LEVELS.indexOf(levelOf(c) ?? 'External'),
      cell: c => {
        const level = levelOf(c);
        return level ? (
          <Box component="span" sx={{ display: 'inline-flex', alignItems: 'center', gap: 0.75 }}>
            <WallSample level={level} size={16} /> {LEVEL_WORDS[level]}
          </Box>
        ) : (
          'No nodes yet'
        );
      },
      minWidth: 820,
    },
    { id: 'endpoint', header: 'Address', sort: c => c.status?.endpoint ?? '', cell: c => (c.status?.endpoint ? <Mono>{c.status.endpoint}</Mono> : '—'), minWidth: 1000 },
    { id: 'age', header: 'Created', sort: c => c.metadata.creationTimestamp ?? '', cell: c => <When at={c.metadata.creationTimestamp} now={v.now} />, minWidth: 700 },
  ];
  return <DataTable label="Hosted clusters" rows={clusters} columns={cols} rowKey={c => c.metadata.name} onOpen={c => nav.push(clusterHref(c.metadata.name))} initialSort={{ id: 'name', dir: 'asc' }} empty={empty} />;
}
