/* Summary: what needs attention in this cluster, its conditions explained, what separates it, its add-ons and versions. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { useAttention } from '../../api/derived';
import { useClusterRights } from '../../api/permissions';
import { conditionRows } from '../../model/conditions';
import { bytes, parseQuantity } from '../../model/format';
import { clusterLevel, Layer, layers } from '../../model/isolation';
import { networkWall } from '../../model/isolation';
import { plain } from '../../model/plain';
import { HostedCluster } from '../../model/types';
import { clusterHref } from '../../shell/nav';
import { useSettings } from '../../shell/settings';
import { Columns, KV, LinkAction, Mono, Panel, When } from '../../ui/kit';
import { Glyph, StateLabel } from '../../ui/Mark';
import { WallSample } from '../../ui/Plan';
import { useTokens } from '../../ui/useTokens';
import { AttentionPanel } from '../overview/AttentionPanel';
import type { TabProps } from '.';
import { editReason } from './actions';

/** The add-ons as their makers write them; another one keeps its name. */
const ADDON_WORDS: Record<string, string> = { access: 'Access rights', coredns: 'CoreDNS', calico: 'Calico', metallb: 'MetalLB', 'load-balancer': 'Addresses for Services' };

function ConditionsPanel({ c }: { c: HostedCluster }) {
  const t = useTokens();
  const v = useCloister();
  const [settings] = useSettings();
  const rows = conditionRows(c, v.now);
  return (
    <Panel title="How it is built, step by step" dense>
      <Box component="ol" sx={{ listStyle: 'none', m: 0, p: 0 }}>
        {rows.map((r, i) => (
          <Box component="li" key={r.type} sx={{ display: 'grid', gridTemplateColumns: '14px minmax(0, 1fr) auto', columnGap: 1.25, px: 2, py: 1, borderTop: i ? `1px solid ${t.rule}` : 'none' }}>
            <Box sx={{ pt: 0.5 }}>
              <Glyph tone={r.tone} size={10} title={r.state} />
            </Box>
            <Box sx={{ minWidth: 0 }}>
              <Box sx={{ fontSize: t.type.body, fontWeight: 600 }}>
                {r.title}
                {settings.details && (
                  <Box component="span" sx={{ ml: 1, fontWeight: 400, fontSize: t.type.small, color: t.muted }}>
                    <Mono>
                      {r.type}
                      {r.condition?.reason ? ` ${r.condition.reason}` : ''}
                    </Mono>
                  </Box>
                )}
              </Box>
              <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '75ch', overflowWrap: 'anywhere' }}>
                {r.condition ? (r.tone === 'ok' ? r.means : r.says || r.means) : `${r.state}.`}
                {r.tone === 'warn' && r.look && <Box sx={{ color: t.text }}>{r.look}</Box>}
              </Box>
            </Box>
            <Box sx={{ textAlign: 'right', fontSize: t.type.small, color: t.muted }}>
              {(r.tone === 'warn' || r.tone === 'move') && r.tab ? <LinkAction to={clusterHref(c.metadata.name, r.tab)}>Look</LinkAction> : <When at={r.condition?.lastTransitionTime} now={v.now} />}
            </Box>
          </Box>
        ))}
      </Box>
    </Panel>
  );
}

function IsolationPanel({ c, pools }: Pick<TabProps, 'c' | 'pools'>) {
  const t = useTokens();
  const v = useCloister();
  const rights = useClusterRights(c.metadata.name);
  const platform = v.config?.status?.platform;
  const ls: Layer[] = layers(c, pools, v.providers.items, platform);
  return (
    <Panel
      title="What separates it from this cluster"
      dense
      actions={
        <LinkAction to={clusterHref(c.metadata.name, 'edit')} reason={editReason(c, rights)}>
          Change it
        </LinkAction>
      }
    >
      <Box sx={{ display: 'flex', gap: 1.5, px: 2, py: 1.5, alignItems: 'center', borderBottom: `1px solid ${t.rule}` }}>
        <WallSample level={clusterLevel(c, pools, v.providers.items)} breached={networkWall(c, platform) === false} size={42} />
        <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '60ch' }}>The wall of the plan is drawn from these facts. An open corner means that something here is missing.</Box>
      </Box>
      <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0 }}>
        {ls.map((l, i) => (
          <Box component="li" key={l.id} sx={{ display: 'grid', gridTemplateColumns: '14px minmax(0, 1fr)', columnGap: 1.25, px: 2, py: 1.1, borderTop: i ? `1px solid ${t.rule}` : 'none' }}>
            <Box sx={{ pt: 0.5 }}>
              <Glyph tone={l.tone} size={10} title={l.tone === 'ok' ? 'In place' : l.tone === 'idle' ? 'Note' : 'Missing'} />
            </Box>
            <Box>
              <Box sx={{ fontSize: t.type.body, fontWeight: 600 }}>{l.title}</Box>
              <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '75ch', overflowWrap: 'anywhere' }}>{l.text}</Box>
              {l.fix && <Box sx={{ fontSize: t.type.small, maxWidth: '75ch' }}>{l.fix}</Box>}
            </Box>
          </Box>
        ))}
      </Box>
    </Panel>
  );
}

function VersionPanel({ c }: { c: HostedCluster }) {
  const t = useTokens();
  const v = useCloister();
  // The operator keeps them newest first.
  const past = c.status?.versionHistory ?? [];
  return (
    <Panel title="Versions">
      {past.length ? (
        <Box component="ol" sx={{ listStyle: 'none', m: 0, p: 0, fontSize: t.type.body }}>
          {past.map((h, i) => (
            <Box component="li" key={`${h.version}/${h.startedAt}`} sx={{ display: 'flex', gap: 1, py: 0.4, justifyContent: 'space-between' }}>
              <Box component="span" sx={{ fontWeight: i ? 400 : 600 }}>
                {h.version}
              </Box>
              <Box component="span" sx={{ color: t.muted, fontSize: t.type.small }}>{h.completedAt ? <>since <When at={h.completedAt} now={v.now} /></> : <>started <When at={h.startedAt} now={v.now} />, not finished</>}</Box>
            </Box>
          ))}
        </Box>
      ) : (
        <Box sx={{ fontSize: t.type.body, color: t.muted }}>{c.spec.kubernetesVersion} is asked for; nothing runs yet.</Box>
      )}
    </Panel>
  );
}

function PartsPanel({ c }: { c: HostedCluster }) {
  const t = useTokens();
  const addons = c.status?.addons ?? [];
  const cap = c.status?.capacity ?? {};
  const v = useCloister();
  const tone = conditionRows(c, v.now).find(r => r.type === 'AddonsReady')?.tone;
  return (
    <Panel title="Inside">
      <KV
        labelWidth={120}
        rows={[
          ['CPUs', cap.cpu ?? 'None yet'],
          ['Memory', cap.memory ? bytes(parseQuantity(cap.memory)) : 'None yet'],
          ['Room for pods', cap.pods ?? 'None yet'],
        ]}
      />
      <Box component="h3" sx={{ fontSize: t.type.body, fontWeight: 600, mt: 2, mb: 0.5 }}>
        Add-ons Cloister keeps
      </Box>
      {addons.length ? (
        <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0, fontSize: t.type.body }}>
          {addons.map(a => (
            <Box component="li" key={a.name} sx={{ display: 'flex', gap: 1, justifyContent: 'space-between', flexWrap: 'wrap', py: 0.35 }}>
              <span>
                {ADDON_WORDS[a.name] ?? a.name} <Box component="span" sx={{ color: t.muted, fontSize: t.type.small }}>{a.version}</Box>
              </span>
              <Box component="span" sx={{ flex: 'none' }}>
              <StateLabel tone={a.ready ? 'ok' : tone === 'move' ? 'move' : 'warn'} title={a.message}>
                {a.ready ? 'Ready' : tone === 'move' ? 'Starting' : 'Not ready'}
              </StateLabel>
              </Box>
              {/* An add-on that works and still has something to say: Services left without an address, for one. */}
              {a.ready && a.message && <Box sx={{ flex: '1 0 100%', fontSize: t.type.small, color: t.muted }}>{plain(a.message)}</Box>}
            </Box>
          ))}
        </Box>
      ) : (
        <Box sx={{ fontSize: t.type.small, color: t.muted }}>None reported yet.</Box>
      )}
    </Panel>
  );
}

export function SummaryTab({ c, pools }: TabProps) {
  const found = useAttention().filter(a => a.cluster === c.metadata.name);
  return (
    <>
      {found.length > 0 && <AttentionPanel items={found} />}
      <Columns min={420}>
        <ConditionsPanel c={c} />
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 2, minWidth: 0 }}>
          <IsolationPanel c={c} pools={pools} />
          <Columns min={220}>
            <PartsPanel c={c} />
            <VersionPanel c={c} />
          </Columns>
        </Box>
      </Columns>
    </>
  );
}
