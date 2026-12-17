/*
 * What the hosted clusters reserve of this cluster: one bar for CPU and
 * one for memory, a segment per cluster, then a line each. Control planes
 * and nodes are apart in the numbers. Physical machines take nothing here.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { allocatable, Amount, cores, plus, Share, shares, ZERO } from '../../model/capacity';
import { bytes } from '../../model/format';
import { titleOf } from '../../model/names';
import { clusterHref } from '../../shell/nav';
import { Panel, RLink } from '../../ui/kit';
import { tabular } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';

/** Steps of one stone colour: the bars compare sizes, they do not carry a state. */
const SHADES = { dark: ['#C9B7A4', '#A08E7E', '#7C6D61', '#E0D3C5', '#8F8073'], light: ['#8A7565', '#B29F8F', '#6B594C', '#CBBCAE', '#9C8877'] };

const pct = (a: number, total: number) => (total > 0 ? (a / total) * 100 : 0);

function Bar({ label, of, total, list, show, shade }: { label: string; of: (a: Amount) => number; total: Amount; list: Share[]; show: (n: number) => string; shade: (i: number) => string }) {
  const t = useTokens();
  const taken = of(list.map(s => s.total).reduce(plus, ZERO));
  const all = of(total);
  return (
    <Box sx={{ mb: 1.5 }}>
      <Box sx={{ display: 'flex', justifyContent: 'space-between', gap: 1, fontSize: t.type.body, mb: 0.5, ...tabular }}>
        <span>{label}</span>
        <Box component="span" sx={{ color: t.muted }}>
          {show(taken)} of {show(all)} ({Math.round(pct(taken, all))} %)
        </Box>
      </Box>
      <Box role="img" aria-label={`${label}: hosted clusters reserve ${show(taken)} of ${show(all)}`} sx={{ display: 'flex', height: 10, gap: '2px', background: t.meterTrack, borderRadius: '2px', overflow: 'hidden' }}>
        {list.map((s, i) => of(s.total) > 0 && <Box key={s.cluster} title={`${s.cluster}: ${show(of(s.total))}`} sx={{ width: `${pct(of(s.total), Math.max(all, taken))}%`, minWidth: 2, background: shade(i) }} />)}
      </Box>
    </Box>
  );
}

export function TakenPanel() {
  const t = useTokens();
  const v = useCloister();
  const list = React.useMemo(() => shares(v.pods.items), [v.pods.items]);
  const total = React.useMemo(() => allocatable(v.nodes.items), [v.nodes.items]);
  const shades = SHADES[t.dark ? 'dark' : 'light'];
  const shade = (i: number) => shades[i % shades.length];
  const name = (n: string) => {
    const c = v.clusters.items.find(x => x.metadata.name === n);
    return c ? titleOf(c) : n;
  };
  return (
    <Panel title="Taken here">
      {v.pods.forbidden || v.nodes.forbidden ? (
        <Box sx={{ fontSize: t.type.body, color: t.muted }}>Your role cannot list the {v.pods.forbidden ? 'pods' : 'nodes'} of this cluster, so Cloister cannot say what the hosted clusters take.</Box>
      ) : !v.pods.loaded || !v.nodes.loaded ? (
        <Box sx={{ fontSize: t.type.body, color: t.muted }}>Adding up…</Box>
      ) : (
        <>
          <Bar label="CPUs" of={a => a.cpu} total={total} list={list} show={cores} shade={shade} />
          <Bar label="Memory" of={a => a.memory} total={total} list={list} show={bytes} shade={shade} />
          {list.length > 0 && (
            <Box component="table" aria-label="Reserved by cluster" sx={{ width: '100%', borderCollapse: 'collapse', fontSize: t.type.small, ...tabular, '& td, & th': { py: 0.4, textAlign: 'right' }, '& th': { color: t.muted, fontWeight: 600 } }}>
              <thead>
                <tr>
                  <Box component="th" scope="col" sx={{ textAlign: 'left !important' }}>
                    Cluster
                  </Box>
                  <th scope="col">CPUs</th>
                  <th scope="col">Memory</th>
                </tr>
              </thead>
              <tbody>
                {list.slice(0, 8).map((s, i) => (
                  <tr key={s.cluster} title={`Control plane ${cores(s.controlPlane.cpu)} CPUs and ${bytes(s.controlPlane.memory)}, nodes ${cores(s.nodes.cpu)} CPUs and ${bytes(s.nodes.memory)}`}>
                    <Box component="td" sx={{ textAlign: 'left !important', maxWidth: 160, overflow: 'hidden', textOverflow: 'ellipsis' }}>
                      <Box component="span" aria-hidden sx={{ display: 'inline-block', width: 8, height: 8, mr: 0.75, background: shade(i) }} />
                      <RLink to={clusterHref(s.cluster)}>{name(s.cluster)}</RLink>
                    </Box>
                    <td>{cores(s.total.cpu)}</td>
                    <td>{bytes(s.total.memory)}</td>
                  </tr>
                ))}
              </tbody>
            </Box>
          )}
          <Box sx={{ mt: 1, fontSize: t.type.small, color: t.muted }}>Reserved by their pods here, whether used or not. Nodes on physical machines take nothing here.</Box>
        </>
      )}
    </Panel>
  );
}
