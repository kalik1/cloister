/*
 * The activity strip: what runs now, or what just finished (for a few
 * seconds), bottom right. Its toast repeats the verb ("Upgrade demo").
 * The Activity view has every task.
 */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import ButtonBase from '@mui/material/ButtonBase';
import React from 'react';
import { useTasks } from '../api/tasks';
import { clip } from '../model/format';
import { Glyph } from '../ui/Mark';
import { STATE } from '../ui/tokens';
import { useTokens } from '../ui/useTokens';
import { useNav } from './nav';

export function ActivityStrip() {
  const list = useTasks();
  const t = useTokens();
  const nav = useNav();
  const [now, setNow] = React.useState(Date.now());
  React.useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, []);
  const shown = list.filter(o => (o.status === 'running' && now - o.started < 10 * 60_000) || (o.finished && now - o.finished < 8000)).slice(0, 3);
  return (
    <Box aria-live="polite" sx={{ position: 'fixed', right: 20, bottom: 20, zIndex: 1300, display: 'flex', flexDirection: 'column', gap: 1, maxWidth: 'min(440px, calc(100vw - 40px))' }}>
      {shown.map(o => {
        const tone = o.status === 'failed' ? 'err' : o.status === 'warning' ? 'warn' : o.status === 'done' ? 'ok' : 'move';
        return (
          <ButtonBase
            key={o.id}
            onClick={() => nav.go('activity')}
            sx={{
              display: 'flex',
              gap: 1.25,
              alignItems: 'flex-start',
              textAlign: 'left',
              fontFamily: 'inherit',
              background: t.band,
              color: t.bandText,
              border: `1px solid ${t.bandEdge}`,
              borderLeft: `3px solid ${STATE[tone]}`,
              borderRadius: `${t.radius.panel}px`,
              px: 1.75,
              py: 1.25,
              '&:focus-visible': { outline: `2px solid ${t.bandText}` },
            }}
          >
            <Box sx={{ mt: 0.5 }}>{o.status === 'done' ? <Icon icon="mdi:check" width={16} color={STATE.ok} /> : <Glyph tone={tone} size={12} />}</Box>
            <Box sx={{ minWidth: 0 }}>
              <Box sx={{ fontSize: t.type.body, fontWeight: 600 }}>{o.title}</Box>
              {o.message && (
                <Box title={o.message} sx={{ fontSize: t.type.small, color: t.bandMuted, overflowWrap: 'anywhere' }}>
                  {clip(o.message, 240)}
                </Box>
              )}
            </Box>
          </ButtonBase>
        );
      })}
    </Box>
  );
}
