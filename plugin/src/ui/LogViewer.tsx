/*
 * A log for people: each line's time, level and message, filters by level
 * and words, follow, save as a file. Shared by the control plane's
 * components and the hosted cluster's pods. The caller reads the text.
 */

import Box from '@mui/material/Box';
import MenuItem from '@mui/material/MenuItem';
import TextField from '@mui/material/TextField';
import React from 'react';
import { saveFile } from '../api/files';
import { filterLines, LogLevel, parseLogLine } from '../model/logs';
import { Action, Toolbar } from './kit';
import { STATE, stateText, tabular } from './tokens';
import { useTokens } from './useTokens';

const LIMIT = 2000;

export function LogViewer({ text, fileName, extra, height = '60vh' }: { text: string; fileName: string; extra?: React.ReactNode; height?: string }) {
  const t = useTokens();
  const lines = React.useMemo(() => text.split('\n').filter(Boolean).map(parseLogLine), [text]);
  const [level, setLevel] = React.useState<LogLevel>('debug');
  const [q, setQ] = React.useState('');
  const shown = React.useMemo(() => filterLines(lines, level, q), [lines, level, q]);
  const visible = shown.slice(-LIMIT);
  const box = React.useRef<HTMLOListElement>(null);
  // New lines stay in view only for a reader who is at the end already.
  const atEnd = React.useRef(true);
  React.useEffect(() => {
    if (atEnd.current && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [visible]);
  return (
    <Box sx={{ border: `1px solid ${t.rule}`, borderRadius: `${t.radius.panel}px`, background: t.surface }}>
      <Toolbar sx={{ gap: 1.5 }}>
        {extra}
        <TextField select size="small" label="Show" value={level} onChange={e => setLevel(e.target.value as LogLevel)} sx={{ minWidth: 190 }}>
          <MenuItem value="debug">Everything</MenuItem>
          <MenuItem value="info">Information and up</MenuItem>
          <MenuItem value="warn">Warnings and errors</MenuItem>
          <MenuItem value="error">Errors only</MenuItem>
        </TextField>
        <TextField size="small" label="Search" value={q} onChange={e => setQ(e.target.value)} inputProps={{ spellCheck: false }} sx={{ minWidth: 200 }} />
        <Box sx={{ flex: 1 }} />
        <Box sx={{ fontSize: t.type.small, color: t.muted, ...tabular }}>
          {shown.length} of {lines.length} lines
        </Box>
        <Action icon="mdi:tray-arrow-down" onClick={() => saveFile(fileName, text)} reason={lines.length ? null : 'There is nothing to save'}>
          Save the log
        </Action>
      </Toolbar>
      <Box
        component="ol"
        ref={box}
        tabIndex={0}
        aria-label="Log lines"
        onScroll={(e: React.UIEvent<HTMLOListElement>) => {
          const el = e.currentTarget;
          atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
        }}
        sx={{ m: 0, p: 0, listStyle: 'none', maxHeight: height, overflow: 'auto', fontFamily: t.font.mono, fontSize: t.type.small, '&:focus-visible': { outline: `2px solid ${t.focus}` } }}
      >
        {shown.length > LIMIT && <Box component="li" sx={{ px: 1.5, py: 0.75, color: t.muted }}>The last {LIMIT} of {shown.length} lines. Save the log to read them all.</Box>}
        {visible.map((l, i) => {
          const tone = l.level === 'error' ? 'err' : l.level === 'warn' ? 'warn' : null;
          return (
            <Box
              component="li"
              key={i}
              sx={{ display: 'flex', gap: 1.5, px: 1.5, py: 0.25, background: tone ? t.tint[tone] : undefined, borderLeft: `3px solid ${tone ? STATE[tone] : 'transparent'}` }}
            >
              <Box component="span" sx={{ color: t.muted, flex: 'none', ...tabular }} title={l.time ? new Date(l.time).toLocaleString() : undefined}>
                {l.time ? new Date(l.time).toLocaleTimeString() : ''}
              </Box>
              {l.level && (
                <Box component="span" sx={{ flex: 'none', width: 40, color: tone ? stateText(tone, t.dark) : t.muted }}>
                  {l.level}
                </Box>
              )}
              <Box component="span" sx={{ minWidth: 0, overflowWrap: 'anywhere', whiteSpace: 'pre-wrap' }}>
                {l.msg}
              </Box>
            </Box>
          );
        })}
        {!visible.length && <Box component="li" sx={{ p: 2, color: t.muted }}>{lines.length ? 'No line matches.' : 'The log is empty.'}</Box>}
      </Box>
    </Box>
  );
}
