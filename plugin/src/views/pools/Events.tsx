/* A list of events: when, about what, what happened. Warnings carry their glyph and word. */

import Box from '@mui/material/Box';
import React from 'react';
import { Mono, Notice, When } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { EventLine } from './useEvents';

export function Events({ lines, error, now, empty = 'Kubernetes has nothing to say about it in the last hour.' }: { lines: EventLine[] | null; error: string | null; now: number; empty?: string }) {
  const t = useTokens();
  if (error && !lines) return <Notice tone="warn" title="The history cannot be read">{error}</Notice>;
  if (!lines) return <Box sx={{ color: t.muted, fontSize: t.type.body }}>Reading the history…</Box>;
  if (!lines.length) return <Box sx={{ color: t.muted, fontSize: t.type.body }}>{empty}</Box>;
  return (
    <Box component="ol" sx={{ listStyle: 'none', m: 0, p: 0, fontSize: t.type.body }}>
      {lines.slice(0, 60).map((e, i) => (
        <Box component="li" key={e.key} sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', md: '110px minmax(0, 1fr)' }, gap: { xs: 0, md: 2 }, py: 1, borderTop: i ? `1px solid ${t.rule}` : 'none' }}>
          <Box sx={{ color: t.muted, fontSize: t.type.small }}>
            <When at={e.at} now={now} />
          </Box>
          <Box sx={{ minWidth: 0 }}>
            <Box sx={{ display: 'flex', gap: 1, flexWrap: 'wrap', alignItems: 'baseline' }}>
              {e.warning ? <StateLabel tone="warn">{e.reason}</StateLabel> : <Box sx={{ fontWeight: 600 }}>{e.reason}</Box>}
              <Mono muted>{e.about}</Mono>
              {e.times > 1 && <Box sx={{ color: t.muted, fontSize: t.type.small }}>{e.times} times</Box>}
            </Box>
            <Box sx={{ overflowWrap: 'anywhere' }}>{e.message}</Box>
          </Box>
        </Box>
      ))}
    </Box>
  );
}
