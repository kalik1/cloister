/*
 * The app-bar badge on every Headlamp page: the worst thing that needs
 * attention among the hosted clusters (src/model/attention.ts), from lists
 * polled once a minute. Nothing is asked of a cluster that does not serve
 * Cloister's API (discovery, cached for the session), and the badge hides
 * when nothing needs a person: it is a call, not a status light. A click
 * opens Cloister.
 */

import Box from '@mui/material/Box';
import ButtonBase from '@mui/material/ButtonBase';
import Tooltip from '@mui/material/Tooltip';
import React from 'react';
import { useHistory } from 'react-router-dom';
import { CloisterConfigClass, HostClass, HostedClusterClass, NodePoolClass } from '../api/classes';
import { currentCluster } from '../api/client';
import { useApiGroupServed } from '../api/discovery';
import { attention, summarize } from '../model/attention';
import { API_GROUP, CloisterConfig, CONFIG_NAME, SYSTEM_NAMESPACE } from '../model/types';
import { CourtMark } from '../ui/Mark';
import { hrefFor } from './nav';

function items(res: any): any[] | null {
  const list: any[] | null = res?.items ?? res?.[0] ?? null;
  return list ? list.map(i => i?.jsonData ?? i) : null;
}

const MINUTE = { refetchInterval: 60_000 };
const SHOWN = 6;

function Badge() {
  const history = useHistory();
  const clusters = items((HostedClusterClass as any).useList(MINUTE));
  const pools = items((NodePoolClass as any).useList(MINUTE));
  const hosts = items((HostClass as any).useList({ ...MINUTE, namespace: SYSTEM_NAMESPACE }));
  const configs = items((CloisterConfigClass as any).useList(MINUTE)) as CloisterConfig[] | null;
  if (!clusters) return null;
  const found = attention({ now: Date.now(), clusters, pools: pools ?? [], providers: [], hosts: hosts ?? [], media: [], config: configs?.find(c => c.metadata.name === CONFIG_NAME) ?? null });
  const s = summarize(clusters, found);
  if (!s.problems.length) return null;
  const tip = (
    <Box sx={{ fontSize: '0.8125rem', lineHeight: 1.5, maxWidth: 360 }}>
      {s.problems.slice(0, SHOWN).map(p => (
        <Box key={p.key}>{p.title}</Box>
      ))}
      {s.problems.length > SHOWN && <Box>and {s.problems.length - SHOWN} more</Box>}
      <Box sx={{ mt: 0.5, opacity: 0.8 }}>Click to open Cloister.</Box>
    </Box>
  );
  return (
    <Tooltip title={tip}>
      <ButtonBase
        onClick={() => history.push(hrefFor('overview'))}
        aria-label={`Hosted clusters: ${s.text}. Open Cloister`}
        sx={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: 0.75,
          px: 1,
          py: 0.5,
          mx: 0.5,
          borderRadius: '4px',
          fontFamily: 'inherit',
          fontSize: '0.875rem',
          fontWeight: 500,
          color: 'inherit',
          whiteSpace: 'nowrap',
          maxWidth: 320,
          '&:hover': { background: 'rgba(127,127,127,0.12)' },
          '&:focus-visible': { outline: '2px solid currentColor' },
        }}
      >
        <CourtMark size={18} tone={s.tone} stroke="currentColor" />
        <Box component="span" sx={{ display: { xs: 'none', lg: 'inline' }, overflow: 'hidden', textOverflow: 'ellipsis' }}>
          {s.text}
        </Box>
      </ButtonBase>
    </Tooltip>
  );
}

export function AppBadge() {
  const served = useApiGroupServed(API_GROUP);
  const cluster = currentCluster();
  return cluster && served === true ? <Badge key={cluster} /> : null;
}
