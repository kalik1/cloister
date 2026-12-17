/*
 * The top bar: the mark in the colour of the worst state, that state in
 * words, the search, the live stamp and refresh; below it the views.
 */

import Box from '@mui/material/Box';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import Typography from '@mui/material/Typography';
import React from 'react';
import { useCloister } from '../api/context';
import { useAttention } from '../api/derived';
import { useLiveStamp } from '../api/live';
import { summarize } from '../model/attention';
import { IconAction } from '../ui/kit';
import { CourtMark } from '../ui/Mark';
import { tabular } from '../ui/tokens';
import { useTokens } from '../ui/useTokens';
import { hrefFor, useNav } from './nav';
import { tabOf, TABS } from './routes';
import { GlobalSearch } from './Search';

/** "Live", "Live, 12 s ago", or the last error, refreshed every 5 s. */
export function LiveStamp() {
  const t = useTokens();
  const live = useLiveStamp();
  const [, tick] = React.useReducer((x: number) => x + 1, 0);
  React.useEffect(() => {
    const id = window.setInterval(tick, 5000);
    return () => window.clearInterval(id);
  }, []);
  if (!live.at && !live.error) return null;
  const s = Math.max(0, Math.round((Date.now() - live.at) / 1000));
  return (
    <Box component="span" title={live.error ?? undefined} sx={{ fontSize: t.type.small, color: live.error ? 'error.main' : t.muted, ...tabular }}>
      {live.error ? (live.at ? `Last update failed (data from ${s} s ago)` : 'The API server does not answer') : s < 5 ? 'Live' : `Live, ${s} s ago`}
    </Box>
  );
}

export function TopBar() {
  const t = useTokens();
  const nav = useNav();
  const v = useCloister();
  const found = useAttention();
  const ready = v.install.status === 'ready';
  const sum = summarize(v.clusters.items, found);
  const waiting = v.hosts.items.filter(h => h.status?.phase === 'Discovered' && !h.spec?.approved).length;
  return (
    <Box component="header" sx={{ background: t.surface, borderBottom: `1px solid ${t.rule}` }}>
      <Box sx={{ display: 'flex', alignItems: 'center', columnGap: 2, rowGap: 0.75, px: { xs: 1.5, md: 3 }, pt: 1.25, pb: 0.5, flexWrap: 'wrap' }}>
        <Box sx={{ display: 'flex', alignItems: 'center', gap: 1 }}>
          <CourtMark size={24} tone={ready && v.clusters.loaded ? sum.tone : undefined} stroke={t.dark ? '#B5A79B' : '#6E5F55'} />
          <Typography component="span" sx={{ fontSize: '1.0625rem', fontWeight: 700 }}>
            Cloister
          </Typography>
        </Box>
        {ready && v.clusters.loaded && !v.clusters.error && (
          <Box role="status" sx={{ fontSize: t.type.body, color: t.muted, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis' }}>
            {sum.text}
          </Box>
        )}
        <Box sx={{ flex: 1 }} />
        {/* On a phone the search is a line of its own, under the name and the refresh button. */}
        {ready && (
          <Box sx={{ order: { xs: 1, sm: 0 }, width: { xs: '100%', sm: 'auto' } }}>
            <GlobalSearch />
          </Box>
        )}
        <LiveStamp />
        <IconAction icon="mdi:refresh" label="Read everything again" onClick={() => v.refresh()} />
      </Box>
      {ready && (
        <Tabs
          value={tabOf(nav.view)}
          variant="scrollable"
          scrollButtons="auto"
          aria-label="Cloister views"
          sx={{
            px: { xs: 0.5, md: 2 },
            minHeight: 40,
            '& .MuiTab-root': { minHeight: 40, textTransform: 'none', fontSize: t.type.body, px: 1.5, minWidth: 0 },
            '& .MuiTab-root.Mui-focusVisible': { outline: `2px solid ${t.focus}`, outlineOffset: -2 },
          }}
        >
          {TABS.map(tab => (
            <Tab
              key={tab.view}
              value={tab.view}
              label={tab.view === 'hosts' && waiting ? `${tab.label} (${waiting} waiting)` : tab.label}
              component="a"
              href={hrefFor(tab.view)}
              onClick={(e: React.MouseEvent) => {
                if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
                e.preventDefault();
                nav.go(tab.view);
              }}
            />
          ))}
        </Tabs>
      )}
    </Box>
  );
}
