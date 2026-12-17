/* Kubernetes events, the newest first, with words and a switch for warnings only. */

import Box from '@mui/material/Box';
import FormControlLabel from '@mui/material/FormControlLabel';
import Switch from '@mui/material/Switch';
import TextField from '@mui/material/TextField';
import React from 'react';
import { Obj } from '../model/types';
import { EventRow, eventRows, matches } from '../model/workloads';
import { Empty, IconAction, Mono, Toolbar, When } from './kit';
import { Glyph } from './Mark';
import { tabular } from './tokens';
import { useTokens } from './useTokens';

const SHOWN = 200;

function Line({ e, now, first, where }: { e: EventRow; now: number; first: boolean; where: boolean }) {
  const t = useTokens();
  return (
    <Box component="li" sx={{ display: 'grid', gridTemplateColumns: { xs: '14px minmax(0, 1fr)', sm: '14px 90px minmax(0, 1fr)' }, columnGap: 1.25, px: 2, py: 1, borderTop: first ? 'none' : `1px solid ${t.rule}`, fontSize: t.type.body }}>
      <Box sx={{ pt: 0.5 }}>
        <Glyph tone={e.warning ? 'warn' : 'idle'} size={9} title={e.warning ? 'Warning' : 'Normal'} />
      </Box>
      <Box sx={{ color: t.muted, fontSize: t.type.small, pt: 0.2, gridColumn: { xs: 2, sm: 'auto' }, ...tabular }}>
        <When at={e.at} now={now} />
        {e.count > 1 && <Box>{e.count} times</Box>}
      </Box>
      <Box sx={{ minWidth: 0, gridColumn: { xs: 2, sm: 'auto' }, overflowWrap: 'anywhere' }}>
        <Box sx={{ fontSize: t.type.small, color: t.muted }}>
          <Box component="span" sx={{ fontWeight: 600, color: t.text }}>
            {e.reason}
          </Box>{' '}
          {e.object.kind}{' '}
          <Mono>
            {where && e.object.namespace ? `${e.object.namespace}/` : ''}
            {e.object.name}
          </Mono>
        </Box>
        {e.message}
      </Box>
    </Box>
  );
}

export function EventTable({ events, loaded, now, onReload, where = true, quiet = 'Kubernetes keeps events for about an hour. Nothing was recorded in that time.' }: { events: Obj[]; loaded: boolean; now: number; onReload?: () => void; where?: boolean; quiet?: string }) {
  const t = useTokens();
  const [q, setQ] = React.useState('');
  const [bad, setBad] = React.useState(false);
  const rows = React.useMemo(() => eventRows(events), [events]);
  const shown = rows.filter(e => (!bad || e.warning) && matches(q, e.reason, e.message, e.object.kind, e.object.name, e.object.namespace));
  return (
    <Box>
      <Toolbar sx={{ gap: 1.5 }}>
        <TextField size="small" label="Search" value={q} onChange={e => setQ(e.target.value)} inputProps={{ spellCheck: false }} sx={{ minWidth: 200 }} />
        <FormControlLabel control={<Switch size="small" checked={bad} onChange={e => setBad(e.target.checked)} />} label={<Box sx={{ fontSize: t.type.body }}>Warnings only</Box>} />
        <Box sx={{ flex: 1 }} />
        <Box sx={{ fontSize: t.type.small, color: t.muted }}>{loaded ? `${shown.length} of ${rows.length}` : 'Reading…'}</Box>
        {onReload && <IconAction icon="mdi:refresh" label="Read the events again" onClick={onReload} />}
      </Toolbar>
      {shown.length > 0 && (
        <Box component="ul" aria-label="Events" sx={{ listStyle: 'none', m: 0, p: 0 }}>
          {shown.slice(0, SHOWN).map((e, i) => (
            <Line key={e.key} e={e} now={now} first={!i} where={where} />
          ))}
        </Box>
      )}
      {shown.length > SHOWN && <Box sx={{ px: 2, py: 1, fontSize: t.type.small, color: t.muted }}>The newest {SHOWN} of {shown.length}. Search to see others.</Box>}
      {loaded && !shown.length && (
        <Empty icon="mdi:bell-outline" title={rows.length ? 'No event matches' : 'No recent event'}>
          {rows.length ? 'Change the words or the switch.' : quiet}
        </Empty>
      )}
    </Box>
  );
}
