/*
 * The first-run guide: what Cloister is in two sentences, what is ready
 * here and what is missing for each kind of node, and the first cluster.
 */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import Typography from '@mui/material/Typography';
import React from 'react';
import { useCloister } from '../../api/context';
import { LEVEL_MEANING } from '../../model/isolation';
import { providerPhase } from '../../model/phase';
import { PlanCell } from '../../model/plan';
import { createClusterHref, k4allAddonUrl, providerHref } from '../../shell/nav';
import { Band, LinkAction, Panel } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { Plan, WallSample } from '../../ui/Plan';
import { bandPrimaryButton } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';
import { createReason } from '../clusters/reasons';

const cell = (i: number): PlanCell => ({ key: `${i}`, pool: 'nodes', tone: 'ok', title: 'A node' });

const PARTS: [string, string][] = [
  ['The court', "is the control plane: the hosted cluster's API server and its own database, as pods here."],
  ['The cells', 'are its nodes: virtual machines, pods or physical machines.'],
  ['The wall', 'is what separates the nodes from this cluster. Its line says how strong it is.'],
  ['The gate', 'is the address of its API server, the one way in.'],
];

export function FirstRun() {
  const t = useTokens();
  const v = useCloister();
  const providers = v.providers.items.filter(p => p.spec.enabled !== false);
  const kubevirtPage = v.capabilities.k4all && !v.capabilities.kubevirt ? k4allAddonUrl('features') : null;
  return (
    <>
      <Band label="What Cloister does">
        <Box sx={{ display: 'flex', gap: { xs: 2, md: 4 }, alignItems: 'center', flexWrap: 'wrap' }}>
          <Plan size={190} plan={{ level: 'VirtualMachine', breached: false, open: true, court: 'ok', etcd: { desired: 3, ready: 3 }, cells: [0, 1, 2, 3, 4].map(cell), per: 1, label: 'A hosted cluster from above: a wall, five nodes along it, the control plane in the middle, a gate.' }} />
          <Box sx={{ flex: '1 1 340px', minWidth: 0 }}>
            <Typography component="h1" sx={{ fontSize: t.type.verdict, fontWeight: 500, lineHeight: 1.35, maxWidth: '52ch' }}>
              Run whole Kubernetes clusters inside this one, each behind its own wall.
            </Typography>
            <Box component="dl" sx={{ m: 0, mt: 1.5, fontSize: t.type.body, maxWidth: '65ch', display: 'grid', gridTemplateColumns: 'max-content minmax(0, 1fr)', columnGap: 1.5, rowGap: 0.5 }}>
              {PARTS.map(([k, text]) => (
                <React.Fragment key={k}>
                  <Box component="dt" sx={{ fontWeight: 600 }}>
                    {k}
                  </Box>
                  <Box component="dd" sx={{ m: 0, color: t.bandMuted }}>
                    {text}
                  </Box>
                </React.Fragment>
              ))}
            </Box>
            <Box sx={{ mt: 2 }}>
              <LinkAction to={createClusterHref()} variant="contained" icon="mdi:plus" reason={createReason(v.permissions)} sx={bandPrimaryButton(t)}>
                Create the first cluster
              </LinkAction>
            </Box>
          </Box>
        </Box>
      </Band>
      <Panel title="Where its nodes can run here" dense>
        <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0 }}>
          {providers.map((p, i) => {
            const w = providerPhase(p);
            return (
              <Box component="li" key={p.metadata.name} sx={{ display: 'flex', gap: 1.5, alignItems: 'flex-start', px: 2, py: 1.5, borderTop: i ? `1px solid ${t.rule}` : 'none', flexWrap: { xs: 'wrap', sm: 'nowrap' } }}>
                <WallSample level={p.spec.isolation.level} size={26} />
                <Box sx={{ flex: 1, minWidth: 220 }}>
                  <Box sx={{ display: 'flex', gap: 1.5, alignItems: 'center', flexWrap: 'wrap' }}>
                    <Box sx={{ fontSize: t.type.body, fontWeight: 600 }}>{p.spec.displayName}</Box>
                    <StateLabel tone={w.tone}>{w.word}</StateLabel>
                  </Box>
                  <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '75ch', mt: 0.25 }}>{LEVEL_MEANING[p.spec.isolation.level]}</Box>
                  {!p.status?.ready && !!p.status?.missing?.length && (
                    <Box sx={{ fontSize: t.type.small, mt: 0.25 }}>
                      Missing: {p.status.missing.join(', ')}. {(p.spec.requirements ?? []).map(r => r.reason).filter(Boolean).join(' ')}
                    </Box>
                  )}
                </Box>
                {p.status?.ready ? (
                  <LinkAction to={createClusterHref({ provider: p.metadata.name })} reason={createReason(v.permissions)}>
                    Use it
                  </LinkAction>
                ) : p.spec.driver === 'vm' && kubevirtPage ? (
                  <LinkAction to={kubevirtPage}>Turn on KubeVirt in k4all</LinkAction>
                ) : (
                  <LinkAction to={providerHref(p.metadata.name)}>See what it needs</LinkAction>
                )}
              </Box>
            );
          })}
          {!providers.length && (
            <Box component="li" sx={{ display: 'flex', gap: 1, px: 2, py: 2, fontSize: t.type.body, color: t.muted }}>
              <Icon icon="mdi:information-outline" width={18} />
              {v.providers.loaded ? 'No provider of nodes is set up yet. The operator adds its own when it starts.' : 'Reading the providers…'}
            </Box>
          )}
        </Box>
      </Panel>
    </>
  );
}
