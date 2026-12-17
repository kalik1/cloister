/*
 * The drawing of the Networking tab: the cluster inside its wall, the
 * places around it, and a line for each way between them. Open ways are
 * solid, closed ones end at the wall with a bar, ways to look at are amber.
 * The same facts are in the list under it (src/model/reach.ts).
 */

import Box from '@mui/material/Box';
import React from 'react';
import { listWords } from '../../model/format';
import { Path, Place, PLACE_WORDS } from '../../model/reach';
import { STATE } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';

const W = 860;
const H = 372;
const WALL = { x: 280, y: 34, w: 270, h: 304 };
interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}
const BOX: Record<Exclude<Place, 'nodes' | 'api' | 'etcd'>, Rect> = {
  people: { x: 16, y: 88, w: 160, h: 52 },
  internet: { x: 684, y: 34, w: 160, h: 52 },
  lan: { x: 684, y: 118, w: 160, h: 52 },
  host: { x: 684, y: 202, w: 160, h: 52 },
  others: { x: 684, y: 286, w: 160, h: 52 },
};
const API = { x: 310, y: 88, w: 96, h: 52 };
const ETCD = { x: 434, y: 88, w: 86, h: 52 };
const NODES = { x: 310, y: 216, w: 210, h: 92 };

export function drawingLabel(ps: Path[], name: string): string {
  const of = (s: Path['state']) => ps.filter(p => p.state === s).map(p => `${PLACE_WORDS[p.from].toLowerCase()} to ${PLACE_WORDS[p.to].toLowerCase()}`);
  const parts = [`Open: ${listWords(of('open'))}.`, of('closed').length ? `Closed: ${listWords(of('closed'))}.` : '', of('gap').length ? `To look at: ${listWords(of('gap'))}.` : ''];
  return `Who can reach whom around ${name}. ${parts.filter(Boolean).join(' ')}`;
}

function PlaceBox({ b, title, sub }: { b: Rect; title: string; sub?: string }) {
  const t = useTokens();
  return (
    <g>
      <rect x={b.x} y={b.y} width={b.w} height={b.h} fill={t.court} stroke={t.bandEdge} rx={2} />
      <text x={b.x + b.w / 2} y={b.y + b.h / 2 + (sub ? -3 : 5)} textAnchor="middle" fill={t.bandText} fontSize={14} fontWeight={600}>
        {title}
      </text>
      {sub && (
        <text x={b.x + b.w / 2} y={b.y + b.h / 2 + 15} textAnchor="middle" fill={t.bandMuted} fontSize={12}>
          {sub}
        </text>
      )}
    </g>
  );
}

/** From the nodes to a place on the right: through the wall, or stopped at it. */
function WayOut({ b, lane, state, color }: { b: Rect; lane: number; state: Path['state']; color: string }) {
  const y = b.y + b.h / 2;
  const x0 = NODES.x + NODES.w;
  const wall = WALL.x + WALL.w;
  const y0 = NODES.y + 14 + lane * 21;
  if (state === 'closed')
    return (
      <g stroke={color} fill="none" strokeWidth={2}>
        <path d={`M${x0} ${y0} H${wall - 9}`} />
        <path d={`M${wall - 9} ${y0 - 8} V${y0 + 8}`} strokeWidth={4} />
        <path d={`M${wall + 12} ${y0} L${b.x - 18} ${y} H${b.x}`} strokeDasharray="2 6" opacity={0.7} />
      </g>
    );
  return (
    <g stroke={color} fill="none" strokeWidth={2}>
      <path d={`M${x0} ${y0} H${wall + 12} L${b.x - 22} ${y} H${b.x - 8}`} />
      <path d={`M${b.x - 11} ${y - 5} L${b.x - 1} ${y} L${b.x - 11} ${y + 5} Z`} fill={color} stroke="none" />
    </g>
  );
}

export function ReachDrawing({ list, name, breached }: { list: Path[]; name: string; breached: boolean }) {
  const t = useTokens();
  const stateOf = (from: Place, to: Place) => list.find(p => p.from === from && p.to === to)?.state ?? 'open';
  const color = (s: Path['state']) => (s === 'gap' ? STATE.warn : s === 'closed' ? t.bandMuted : t.bandText);
  const gateY = API.y + API.h / 2;
  const toEtcd = stateOf('nodes', 'etcd');
  const ex = ETCD.x + ETCD.w / 2;
  const ax = API.x + API.w / 2;
  return (
    <Box sx={{ overflowX: 'auto' }} tabIndex={0} role="group" aria-label="Drawing, scrolls sideways on narrow screens">
      <Box component="svg" viewBox={`0 0 ${W} ${H}`} role="img" aria-label={drawingLabel(list, name)} sx={{ display: 'block', width: '100%', minWidth: 640, maxWidth: 1040, mx: 'auto', fontFamily: 'inherit' }}>
        <rect x={WALL.x} y={WALL.y} width={WALL.w} height={WALL.h} fill={t.court} />
        {/* The wall, with the gate where people come in. */}
        <path
          d={`M${WALL.x} ${gateY - 14} V${WALL.y} H${WALL.x + WALL.w} V${WALL.y + WALL.h} H${WALL.x} V${gateY + 14}`}
          fill="none"
          stroke={breached ? STATE.warn : t.wall}
          strokeWidth={6}
          strokeDasharray={breached ? '16 10' : undefined}
        />
        <text x={WALL.x + WALL.w / 2} y={WALL.y + 30} textAnchor="middle" fill={t.bandText} fontSize={14} fontWeight={600}>
          {name.length > 28 ? `${name.slice(0, 27)}…` : name}
        </text>
        <PlaceBox b={BOX.people} title="People and tools" sub="kubectl, Headlamp" />
        <PlaceBox b={BOX.internet} title="The internet" />
        <PlaceBox b={BOX.lan} title="Your network" sub="other machines" />
        <PlaceBox b={BOX.host} title="This cluster" sub="pods, Services, nodes" />
        <PlaceBox b={BOX.others} title="Other clusters" sub="hosted here too" />
        <g stroke={t.bandText} fill="none" strokeWidth={2}>
          <path d={`M${BOX.people.x + BOX.people.w} ${gateY} H${API.x - 9}`} />
          <path d={`M${API.x - 11} ${gateY - 5} L${API.x - 1} ${gateY} L${API.x - 11} ${gateY + 5} Z`} fill={t.bandText} stroke="none" />
          <path d={`M${API.x + API.w} ${gateY} H${ETCD.x - 9}`} />
          <path d={`M${ETCD.x - 11} ${gateY - 5} L${ETCD.x - 1} ${gateY} L${ETCD.x - 11} ${gateY + 5} Z`} fill={t.bandText} stroke="none" />
          <path d={`M${ax} ${NODES.y} V${API.y + API.h + 9}`} />
          <path d={`M${ax - 5} ${API.y + API.h + 11} L${ax} ${API.y + API.h + 1} L${ax + 5} ${API.y + API.h + 11} Z`} fill={t.bandText} stroke="none" />
        </g>
        {/* Nodes to etcd: stopped at the court. */}
        <g stroke={color(toEtcd)} fill="none" strokeWidth={2}>
          <path d={`M${ex} ${NODES.y} V${ETCD.y + ETCD.h + (toEtcd === 'closed' ? 34 : 6)}`} />
          {toEtcd === 'closed' && <path d={`M${ex - 8} ${ETCD.y + ETCD.h + 34} H${ex + 8}`} strokeWidth={4} />}
        </g>
        {(['internet', 'lan', 'host', 'others'] as const).map((p, i) => (
          <WayOut key={p} b={BOX[p]} lane={i} state={stateOf('nodes', p)} color={color(stateOf('nodes', p))} />
        ))}
        {[API, ETCD, NODES].map((b, i) => (
          <rect key={i} x={b.x} y={b.y} width={b.w} height={b.h} fill={t.band} stroke={t.wall} strokeWidth={1.5} rx={2} />
        ))}
        <g textAnchor="middle" fill={t.bandText} fontSize={14} fontWeight={600}>
          <text x={ax} y={gateY + 5}>
            API server
          </text>
          <text x={ex} y={gateY + 5}>
            etcd
          </text>
          <text x={NODES.x + NODES.w / 2} y={NODES.y + NODES.h / 2 + 5}>
            Nodes and their pods
          </text>
        </g>
      </Box>
    </Box>
  );
}
