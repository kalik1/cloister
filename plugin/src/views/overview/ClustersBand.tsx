/* The Overview's band: the verdict, New cluster, every cluster's plan and what the walls mean. */

import Box from '@mui/material/Box';
import Typography from '@mui/material/Typography';
import React from 'react';
import { useCloister } from '../../api/context';
import { Attention } from '../../model/attention';
import { count } from '../../model/format';
import { titleOf } from '../../model/names';
import { clusterPhase, worst } from '../../model/phase';
import { verdict } from '../../model/verdict';
import { createClusterHref, hrefFor } from '../../shell/nav';
import { Band, LinkAction } from '../../ui/kit';
import { Glyph } from '../../ui/Mark';
import { bandPrimaryButton } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';
import { PlanCard } from '../clusters/PlanCard';
import { createReason } from '../clusters/reasons';
import { WallLegend } from '../clusters/WallLegend';

/** Plans on the overview; the rest are one click away in the list. */
const SHOWN = 12;
const RANK = { err: 0, warn: 1, move: 2, ok: 3, idle: 4 };

export function ClustersBand({ attention }: { attention: Attention[] }) {
  const t = useTokens();
  const v = useCloister();
  const clusters = v.clusters.items;
  // With many clusters those that need a person come first; with a few, names keep their place.
  const sorted = [...clusters].sort((a, b) => (clusters.length > SHOWN ? RANK[clusterPhase(a).tone] - RANK[clusterPhase(b).tone] : 0) || titleOf(a).localeCompare(titleOf(b), undefined, { numeric: true }));
  const shown = sorted.slice(0, SHOWN);
  const tone = worst(clusters.map(c => clusterPhase(c).tone));
  const notes = attention.filter(a => a.tone !== 'idle').length;
  return (
    <Band label="Hosted clusters">
      <Box sx={{ display: 'flex', gap: 2, alignItems: 'flex-start', flexWrap: 'wrap' }}>
        <Box sx={{ flex: '1 1 320px', minWidth: 0, display: 'flex', gap: 1.25, alignItems: 'flex-start' }}>
          <Box sx={{ pt: '0.45em', flex: 'none' }}>
            <Glyph tone={tone} size={13} />
          </Box>
          <Typography component="h1" sx={{ fontSize: t.type.verdict, fontWeight: 500, lineHeight: 1.35, maxWidth: '65ch', overflowWrap: 'anywhere' }}>
            {verdict(clusters)}
          </Typography>
        </Box>
        <LinkAction to={createClusterHref()} variant="contained" icon="mdi:plus" reason={createReason(v.permissions)} sx={bandPrimaryButton(t)}>
          New cluster
        </LinkAction>
      </Box>
      <Box component="ul" aria-label="Plans of the clusters" sx={{ listStyle: 'none', m: 0, p: 0, mt: 2, display: 'flex', flexWrap: 'wrap', gap: 1, justifyContent: { xs: 'center', sm: 'flex-start' } }}>
        {shown.map(c => (
          <li key={c.metadata.name}>
            <PlanCard c={c} pools={v.pools.items.filter(p => p.spec.clusterName === c.metadata.name)} />
          </li>
        ))}
      </Box>
      <Box sx={{ display: 'flex', gap: 2, flexWrap: 'wrap', alignItems: 'center', mt: 1.5, pt: 1.5, borderTop: `1px solid ${t.bandEdge}`, fontSize: t.type.small, color: t.bandMuted }}>
        <WallLegend levels={clusters.map(c => c.status?.isolation)} />
        <Box sx={{ flex: 1 }} />
        {clusters.length > SHOWN && (
          <LinkAction to={hrefFor('clusters')} variant="text" sx={{ color: t.bandText }}>
            All {clusters.length} clusters
          </LinkAction>
        )}
        {notes > 0 && <span>{count(notes, 'thing needs', 'things need')} attention, below.</span>}
      </Box>
    </Band>
  );
}
