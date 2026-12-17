/* The engine in short: its parts, and what this cluster offers to hosted ones. */

import Box from '@mui/material/Box';
import React from 'react';
import { GatewayState, useCloister } from '../../api/context';
import { ENGINE_WORDS } from '../../model/attention';
import { upperFirst } from '../../model/format';
import { Tone } from '../../model/phase';
import { hrefFor } from '../../shell/nav';
import { LinkAction, Panel } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';

const GATEWAY: Record<GatewayState, [Tone, string]> = {
  checking: ['idle', 'Looking for it'],
  ready: ['ok', 'Ready'],
  missing: ['warn', 'Not installed'],
  unavailable: ['err', 'Does not answer'],
  unknown: ['idle', 'Cannot tell'],
};

function Row({ name, note, tone, word, title }: { name: string; note?: string; tone: Tone; word: string; title?: string }) {
  const t = useTokens();
  return (
    <Box component="li" sx={{ display: 'flex', gap: 1, alignItems: 'baseline', py: 0.5, fontSize: t.type.body }}>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        {name}
        {note && <Box component="span" sx={{ color: t.muted, fontSize: t.type.small }}> {note}</Box>}
      </Box>
      <StateLabel tone={tone} title={title}>
        {word}
      </StateLabel>
    </Box>
  );
}

export function EnginePanel() {
  const t = useTokens();
  const v = useCloister();
  const st = v.config?.status;
  const p = st?.platform;
  const [gwTone, gwWord] = GATEWAY[v.capabilities.gateway];
  return (
    <Panel title={st?.version ? `Engine, Cloister ${st.version}` : 'Engine'} actions={<LinkAction to={hrefFor('settings', 'engine')}>Open it</LinkAction>}>
      {!v.config && v.configs.loaded && (
        <Box sx={{ fontSize: t.type.body, color: t.muted, mb: 1 }}>
          {v.configs.forbidden ? "Your role cannot read Cloister's settings, so its parts are not shown." : 'The operator has not reported its parts yet. Is the Deployment cloister-controller running in cloister-system?'}
        </Box>
      )}
      <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0 }}>
        {(st?.engine ?? []).map(e => (
          <Row key={e.name} name={upperFirst(ENGINE_WORDS[e.name] ?? e.name)} note={e.version} tone={e.ready ? 'ok' : 'err'} word={e.ready ? 'Ready' : 'Not ready'} title={e.message} />
        ))}
        <Row name="Gateway" tone={gwTone} word={gwWord} title="It reaches into hosted clusters for you" />
        {p && <Row name="Network policies" note={p.networkPolicyEngine ? `enforced by ${p.networkPolicyEngine}` : undefined} tone={p.networkPolicyEngine ? 'ok' : 'err'} word={p.networkPolicyEngine ? 'Enforced' : 'Not enforced'} />}
        {p && <Row name="Virtual machines" note="KubeVirt" tone={p.kubeVirt ? 'ok' : 'idle'} word={p.kubeVirt ? 'Available' : 'Not installed'} />}
        {v.config && <Row name="Physical machines" note="boot server" tone={st?.bootURL ? 'ok' : 'idle'} word={st?.bootURL ? 'Running' : v.config.spec?.metal?.enabled ? 'Starting' : 'Off'} />}
      </Box>
    </Panel>
  );
}
