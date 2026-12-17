/* A hosted cluster on the band: its plan, its name, its state and version. One link to its page. */

import Box from '@mui/material/Box';
import React from 'react';
import { Link as RouterLink } from 'react-router-dom';
import { useCloister } from '../../api/context';
import { count } from '../../model/format';
import { LEVEL_WORDS } from '../../model/isolation';
import { titleOf } from '../../model/names';
import { clusterPhase } from '../../model/phase';
import { planOf } from '../../model/plan';
import { HostedCluster, NodePool } from '../../model/types';
import { currentVersion } from '../../model/version';
import { clusterHref } from '../../shell/nav';
import { Glyph } from '../../ui/Mark';
import { Plan } from '../../ui/Plan';
import { tabular } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';

/** The plan's facts, computed once per change of the lists. */
export function usePlan(c: HostedCluster, pools: NodePool[]) {
  const v = useCloister();
  return React.useMemo(() => planOf(c, pools, { providers: v.providers.items, platform: v.config?.status?.platform }), [c, pools, v.providers.items, v.config]);
}

/** A cluster named "new" is linked with its tab: the plain link would read as "create". */
export const pageOf = (c: HostedCluster) => clusterHref(c.metadata.name);

export function PlanCard({ c, pools, size = 116 }: { c: HostedCluster; pools: NodePool[]; size?: number }) {
  const t = useTokens();
  const plan = usePlan(c, pools);
  const ph = clusterPhase(c);
  const nodes = c.status?.nodes;
  return (
    <Box
      component={RouterLink}
      to={pageOf(c)}
      sx={{
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        gap: 0.75,
        width: size + 40,
        p: 1,
        borderRadius: `${t.radius.panel}px`,
        color: t.bandText,
        textDecoration: 'none',
        textAlign: 'center',
        '&:hover': { background: 'rgba(255,255,255,0.05)' },
        '&:focus-visible': { outline: `2px solid ${t.bandText}`, outlineOffset: -2 },
      }}
    >
      <Plan plan={plan} size={size} />
      <Box sx={{ fontWeight: 600, fontSize: t.type.body, maxWidth: '100%', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={titleOf(c)}>
        {titleOf(c)}
      </Box>
      <Box sx={{ display: 'inline-flex', alignItems: 'center', gap: 0.75, fontSize: t.type.small }}>
        <Glyph tone={ph.tone} size={9} /> {ph.word}
      </Box>
      <Box sx={{ fontSize: t.type.small, color: t.bandMuted, ...tabular }}>
        {currentVersion(c)}, {nodes ? `${nodes.ready}/${nodes.desired} nodes` : count(0, 'node')}
        {plan.level && <Box>{LEVEL_WORDS[plan.level]}</Box>}
      </Box>
    </Box>
  );
}
