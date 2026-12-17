/*
 * The plan of a hosted cluster, from above: the wall by its isolation
 * level, breaches, the gate, the court with the etcd members, a cell per
 * node (DESIGN.md "The idea"; the data is src/model/plan.ts). It lives on
 * the band, dark in both themes. As a picture it has one sentence for
 * screen readers; with `onCell` the cells are buttons to the machines.
 */

import Box from '@mui/material/Box';
import { keyframes } from '@mui/material/styles';
import React from 'react';
import { Plan as PlanData, PlanCell, ring, spaced } from '../model/plan';
import { IsolationLevel } from '../model/types';
import { STATE } from './tokens';
import { useTokens } from './useTokens';

const pulse = keyframes`
  0%, 100% { opacity: 1; }
  50% { opacity: 0.35; }
`;
const moving = { animation: `${pulse} 1.6s ease-in-out infinite`, '@media (prefers-reduced-motion: reduce)': { animation: 'none' } };

const SIZE = 100;

/** The wall's four sides with the gate at the bottom middle; `cut` leaves the corners open (a breach). */
function wallPath(inset: number, gate: number, cut: number): string {
  const a = inset;
  const b = SIZE - inset;
  const m = SIZE / 2;
  const g = gate / 2;
  if (!cut) return `M${m - g} ${b} H${a} V${a} H${b} V${b} H${m + g}`;
  return `M${m - g} ${b} H${a + cut} M${a} ${b - cut} V${a + cut} M${a + cut} ${a} H${b - cut} M${b} ${a + cut} V${b - cut} M${b - cut} ${b} H${m + g}`;
}

/** Short strokes in the open corners. */
function breachPath(inset: number, cut: number): string {
  const a = inset;
  const b = SIZE - inset;
  const c = cut * 0.62;
  return `M${a} ${a + c} L${a + c} ${a} M${b - c} ${a} L${b} ${a + c} M${b} ${b - c} L${b - c} ${b} M${a + c} ${b} L${a} ${b - c}`;
}

function Wall({ level, inset, gate, breached, color }: { level: IsolationLevel | null; inset: number; gate: number; breached: boolean; color: string }) {
  const cut = breached ? 9 : 0;
  const line = (i: number, width: number, dash?: string) => <path d={wallPath(i, gate, cut)} fill="none" stroke={color} strokeWidth={width} strokeDasharray={dash} strokeLinecap="butt" />;
  return (
    <g>
      {level === 'Machine' && (
        <>
          {line(inset, 1.6)}
          {line(inset + 3.4, 1.6)}
        </>
      )}
      {level === 'VirtualMachine' && line(inset + 1, 3.2)}
      {level === 'SharedKernel' && line(inset + 1, 1.3, '4 2.6')}
      {(level === 'External' || level === null) && line(inset + 1, 0.8, level === null ? '1 3' : undefined)}
      {breached && <path d={breachPath(inset, cut)} stroke={STATE.warn} strokeWidth={2.2} strokeLinecap="round" fill="none" />}
    </g>
  );
}

function Cell({ c, x, y, s, onCell }: { c: PlanCell; x: number; y: number; s: number; onCell?: (c: PlanCell) => void }) {
  const t = useTokens();
  const color = STATE[c.tone];
  const click = onCell && c.machine ? () => onCell(c) : undefined;
  const body = c.wanted ? (
    <rect x={x + 0.5} y={y + 0.5} width={s - 1} height={s - 1} fill="none" stroke={t.bandMuted} strokeWidth={0.9} strokeDasharray="1.6 1.2" />
  ) : (
    <>
      <rect x={x} y={y} width={s} height={s} fill={c.tone === 'idle' ? 'none' : color} stroke={color} strokeWidth={c.tone === 'idle' ? 1 : 0} />
      {/* A shape as well as a colour: a needs-a-look or failed cell is marked. */}
      {c.tone === 'warn' && <path d={`M${x + s / 2} ${y + s * 0.2} V${y + s * 0.6} M${x + s / 2} ${y + s * 0.74} V${y + s * 0.82}`} stroke={t.band} strokeWidth={s * 0.14} />}
      {c.tone === 'err' && <path d={`M${x + s * 0.25} ${y + s * 0.25} L${x + s * 0.75} ${y + s * 0.75} M${x + s * 0.75} ${y + s * 0.25} L${x + s * 0.25} ${y + s * 0.75}`} stroke={t.band} strokeWidth={s * 0.14} />}
    </>
  );
  if (!click)
    return (
      <Box component="g" sx={c.tone === 'move' ? moving : undefined}>
        <title>{c.title}</title>
        {body}
      </Box>
    );
  return (
    <Box
      component="g"
      role="button"
      tabIndex={0}
      aria-label={c.title}
      onClick={click}
      onKeyDown={(e: React.KeyboardEvent) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          click();
        }
      }}
      sx={{ cursor: 'pointer', outline: 'none', ...(c.tone === 'move' ? moving : {}), '&:hover rect, &:focus-visible rect': { stroke: t.bandText, strokeWidth: 1.4 } }}
    >
      <title>{c.title}</title>
      {/* A larger place to hit than the cell itself. */}
      <rect x={x - 1} y={y - 1} width={s + 2} height={s + 2} fill="transparent" stroke="none" />
      {body}
    </Box>
  );
}

export function Plan({ plan, size = 120, onCell }: { plan: PlanData; size?: number | string; onCell?: (c: PlanCell) => void }) {
  const t = useTokens();
  const places = spaced(plan.cells);
  const { side, slots } = ring(places.length);
  const outside = plan.level === 'External';
  // Cells stand inside the wall; with nodes elsewhere the wall shrinks to the court and they stand outside.
  const margin = outside ? 2 : 10;
  const step = (SIZE - 2 * margin) / side;
  const s = step * 0.68;
  const courtInset = margin + step + (outside ? 5 : 2);
  const court = SIZE - 2 * courtInset;
  const gate = Math.max(step * 0.9, 9);
  const tone = STATE[plan.court];
  const n = Math.max(plan.etcd.desired, 1);
  const es = Math.min(court / (n * 2 + 1), court * 0.24, 9);
  const gateY = outside ? SIZE - (margin + step) : SIZE - 3;
  return (
    <Box
      component="svg"
      viewBox={`0 0 ${SIZE} ${SIZE}`}
      width={size}
      height={size}
      role={onCell ? 'group' : 'img'}
      aria-label={plan.label}
      sx={{ display: 'block', flex: 'none', maxWidth: '100%', overflow: 'visible' }}
    >
      {!outside && <rect x={3} y={3} width={SIZE - 6} height={SIZE - 6} fill={t.court} />}
      <Wall level={plan.level} inset={outside ? margin + step : 3} gate={gate} breached={plan.breached === true} color={t.wall} />
      {!plan.open && <path d={`M${SIZE / 2 - gate / 2} ${gateY} H${SIZE / 2 + gate / 2}`} stroke={STATE[plan.court === 'ok' ? 'warn' : plan.court]} strokeWidth={2.4} />}
      <Box component="g" sx={plan.court === 'move' ? moving : undefined}>
        <rect x={courtInset} y={courtInset} width={court} height={court} fill={plan.court === 'idle' ? 'none' : `${tone}33`} stroke={tone} strokeWidth={1.2} />
      </Box>
      {Array.from({ length: n }, (_x, i) => {
        const x = SIZE / 2 - (n * es + (n - 1) * es * 0.6) / 2 + i * es * 1.6;
        const up = i < plan.etcd.ready;
        return <rect key={i} x={x} y={SIZE / 2 - es / 2} width={es} height={es} fill={up ? tone : 'none'} stroke={tone} strokeWidth={0.9} />;
      })}
      {places.map((c, i) => c && <Cell key={c.key} c={c} x={margin + slots[i].x * step + (step - s) / 2} y={margin + slots[i].y * step + (step - s) / 2} s={s} onCell={onCell} />)}
    </Box>
  );
}

const SAMPLE: Omit<PlanData, 'level' | 'label'> = { breached: false, open: true, court: 'ok', etcd: { desired: 1, ready: 1 }, cells: [], per: 1 };

/** A wall alone, small, next to its words (legends, the isolation panel, a provider's level). */
export function WallSample({ level, breached = false, size = 30 }: { level: IsolationLevel | null; breached?: boolean; size?: number }) {
  return (
    <Box aria-hidden sx={{ display: 'inline-flex', flex: 'none', p: '3px', borderRadius: '2px', background: '#2A2320' }}>
      <Plan plan={{ ...SAMPLE, level, breached, label: '' }} size={size} />
    </Box>
  );
}
