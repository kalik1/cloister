/* The live summary beside the new-cluster flow: what is made, what it takes against what is free, how it is kept apart. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { ClusterDraft, draftFootprint, isolationVerdict } from '../../model/clusterSpec';
import { add, Capacity, Footprint, footprintWords, nodeNeeds, placeable } from '../../model/clusterSpecCapacity';
import { bytes, count } from '../../model/format';
import { hostShortage } from '../../model/hosts';
import { NodeProvider } from '../../model/types';
import { Band } from '../../ui/kit';
import { Glyph } from '../../ui/Mark';
import { tabular } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';

/** Why the nodes may not fit here, or null. */
export function roomProblem(d: ClusterDraft, providers: NodeProvider[], cap: Capacity | null): string | null {
  if (!cap) return null;
  const needs = d.pools.flatMap(p => {
    const n = nodeNeeds(providers.find(x => x.metadata.name === p.spec.provider), p.spec.parameters);
    return n ? Array.from({ length: p.spec.replicas ?? 1 }, () => n) : [];
  });
  if (!needs.length) return null;
  const fits = placeable(needs, cap.nodes);
  if (fits === needs.length) return null;
  const biggest = needs.reduce((a, b) => (b.memory > a.memory ? b : a));
  return `${fits ? `Only ${fits} of the ${needs.length} nodes find` : needs.length === 1 ? 'The node does not find' : 'None of the nodes finds'} a node of this cluster with ${footprintWords({ ...biggest, cpu: biggest.cpuShared ? 0 : biggest.cpu, storage: 0 })} free. The rest waits until there is room: choose a smaller size, or fewer nodes.`;
}

function Meter({ label, want, free, total, words }: { label: string; want: number; free: number; total: number; words: (n: number) => string }) {
  const t = useTokens();
  const used = Math.max(0, total - free);
  const over = want > free;
  const pct = (n: number) => `${total ? Math.min(100, (n / total) * 100) : 0}%`;
  return (
    <Box sx={{ mt: 1.25 }}>
      <Box sx={{ display: 'flex', justifyContent: 'space-between', gap: 1, fontSize: t.type.small, ...tabular }}>
        <span>{label}</span>
        <Box component="span" sx={{ color: t.bandMuted }}>
          takes {words(want)}, {words(free)} free
        </Box>
      </Box>
      {/* The words above say the same: the bar is a picture of them. */}
      <Box aria-hidden sx={{ display: 'flex', height: 8, mt: 0.5, borderRadius: '2px', overflow: 'hidden', background: `${t.bandText}1F` }}>
        <Box sx={{ width: pct(used), background: `${t.bandText}59` }} />
        <Box sx={{ width: pct(Math.min(want, free)), background: over ? '#E5A43B' : t.bandText, borderLeft: `1px solid ${t.band}` }} />
      </Box>
    </Box>
  );
}

export function Summary({ draft, capacity, actions }: { draft: ClusterDraft; capacity: Capacity | 'unknown' | null; actions?: React.ReactNode }) {
  const t = useTokens();
  const v = useCloister();
  const providers = v.providers.items;
  const { controlPlane, nodes } = draftFootprint(draft, providers);
  const sum: Footprint = add(controlPlane, nodes);
  const verdict = isolationVerdict(draft, providers, v.config?.status?.platform);
  const cap = capacity && capacity !== 'unknown' ? capacity : null;
  const problem = roomProblem(draft, providers, cap);
  const metal = draft.pools.map(p => hostShortage(v.hosts.items, p, providers.find(x => x.metadata.name === p.spec.provider))).filter(Boolean);
  const s = draft.cluster.spec;
  const total = draft.pools.reduce((n, p) => n + (p.spec.replicas ?? 1), 0);
  const head = { fontSize: t.type.small, color: t.bandMuted, mt: 2, mb: 0.5 };
  return (
    <Band label="What will be created">
      <Box sx={{ fontSize: t.type.title, fontWeight: 600, overflowWrap: 'anywhere' }}>{s.displayName || draft.cluster.metadata.name || 'Your new cluster'}</Box>
      <Box sx={{ color: t.bandMuted, fontSize: t.type.body }}>Kubernetes {s.kubernetesVersion || 'version not chosen'}</Box>
      <Box sx={head}>It is made of</Box>
      <Box component="ul" sx={{ m: 0, pl: 2.25, fontSize: t.type.body, lineHeight: 1.6 }}>
        <li>
          a control plane with {count(s.controlPlane?.replicas ?? 1, 'replica')} and {count(s.etcd?.replicas ?? 1, 'etcd member')}
          {s.etcd?.snapshots?.enabled ? ', with snapshots' : ', without snapshots'}
        </li>
        {draft.pools.map((p, i) => (
          <li key={i}>
            {count(p.spec.replicas ?? 1, 'node')} of {providers.find(x => x.metadata.name === p.spec.provider)?.spec.displayName ?? p.spec.provider}
            {p.spec.autoscaling ? `, up to ${p.spec.autoscaling.max} with the load` : ''}
          </li>
        ))}
        {!total && <li>no nodes: workloads have nowhere to run</li>}
      </Box>
      <Box sx={head}>What it takes from this cluster</Box>
      {cap ? (
        <>
          <Meter label="CPU" want={sum.cpu} free={cap.free.cpu} total={cap.total.cpu} words={n => `${Math.round(n * 10) / 10}`} />
          <Meter label="Memory" want={sum.memory} free={cap.free.memory} total={cap.total.memory} words={n => bytes(n)} />
          {sum.storage > 0 && <Box sx={{ fontSize: t.type.small, mt: 1 }}>And {bytes(sum.storage)} of volumes.</Box>}
        </>
      ) : (
        <Box sx={{ fontSize: t.type.body }}>
          {footprintWords(sum)}
          {capacity === 'unknown' && <Box sx={{ fontSize: t.type.small, color: t.bandMuted }}>What is free cannot be seen with your role.</Box>}
        </Box>
      )}
      {[problem, ...metal].filter(Boolean).map((x, i) => (
        <Box key={i} role="status" sx={{ mt: 1.25, display: 'flex', gap: 1, alignItems: 'baseline', fontSize: t.type.small }}>
          <Glyph tone="warn" />
          <span>{x}</span>
        </Box>
      ))}
      <Box sx={head}>How it is kept apart</Box>
      <Box sx={{ display: 'flex', gap: 1, alignItems: 'baseline', fontWeight: 600 }}>
        <Glyph tone={verdict.tone} /> {verdict.title}
      </Box>
      <Box component="ul" sx={{ m: 0, mt: 0.5, pl: 2.25, fontSize: t.type.small, lineHeight: 1.6 }}>
        {verdict.points.map(p => (
          <li key={p}>{p}</li>
        ))}
      </Box>
      {actions && <Box sx={{ mt: 2.5 }}>{actions}</Box>}
    </Band>
  );
}
