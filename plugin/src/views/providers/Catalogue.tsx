/* The places nodes can run: what each is, what separates its nodes, what it misses, who uses it. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { count } from '../../model/format';
import { LEVEL_MEANING } from '../../model/isolation';
import { providerPhase } from '../../model/phase';
import { NodeProvider } from '../../model/types';
import { ListProblem, Loading } from '../../shell/Gate';
import { createClusterHref, hrefFor, providerHref } from '../../shell/nav';
import { Action, Empty, LinkAction, Page, Panel, RLink } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { LevelChip, providerFix, ProviderIcon, sortProviders } from '../pools/providers';
import { poolsOf, PROVIDER_REASON, setEnabled } from './actions';

function Row({ p }: { p: NodeProvider }) {
  const t = useTokens();
  const v = useCloister();
  const ph = providerPhase(p);
  const pools = poolsOf(v, p);
  const off = p.spec.enabled === false;
  const fix = providerFix(p, v);
  return (
    <Box component="li" sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', md: '40px minmax(0, 1fr) auto' }, gap: { xs: 1, md: 2 }, px: 2, py: 2, borderTop: `1px solid ${t.rule}`, '&:first-of-type': { borderTop: 'none' } }}>
      <Box sx={{ pt: 0.25 }}>
        <ProviderIcon provider={p} size={30} />
      </Box>
      <Box sx={{ minWidth: 0 }}>
        <Box sx={{ display: 'flex', gap: 1.5, alignItems: 'baseline', flexWrap: 'wrap' }}>
          <Box component="h2" sx={{ m: 0, fontSize: t.type.section, fontWeight: 600 }}>
            <RLink to={providerHref(p.metadata.name)}>{p.spec.displayName}</RLink>
          </Box>
          <StateLabel tone={ph.tone}>{ph.word}</StateLabel>
          <LevelChip level={p.spec.isolation?.level} />
        </Box>
        <Box sx={{ mt: 0.5, maxWidth: '75ch' }}>{p.spec.description}</Box>
        <Box sx={{ color: t.muted, maxWidth: '75ch' }}>{p.spec.isolation?.summary || LEVEL_MEANING[p.spec.isolation?.level]}</Box>
        {!!p.status?.missing?.length && !off && (
          <Box sx={{ mt: 1 }}>
            <StateLabel tone="warn" wrap>
              It needs {p.status.missing.join(', ')}
            </StateLabel>{' '}
            {fix && <RLink to={fix.to}>{fix.label}</RLink>}
          </Box>
        )}
        <Box sx={{ mt: 0.5, fontSize: t.type.small, color: t.muted }}>
          {p.spec.type === 'BuiltIn' ? 'Comes with Cloister' : 'Added here, through Cluster API'}, {pools.length ? `used by ${count(pools.length, 'pool')}` : 'not used yet'}
        </Box>
      </Box>
      <Box sx={{ display: 'flex', gap: 1, alignItems: 'flex-start', flexWrap: 'wrap' }}>
        {!off && p.status?.ready && (
          <LinkAction to={createClusterHref({ provider: p.metadata.name })} reason={v.permissions.manageClusters === false ? 'Your role cannot create clusters (cloister-admin)' : null}>
            New cluster on it
          </LinkAction>
        )}
        <Action reason={v.permissions.manageProviders === false ? PROVIDER_REASON : null} onClick={() => setEnabled(v, p, off)}>
          {off ? 'Turn on' : 'Turn off'}
        </Action>
      </Box>
    </Box>
  );
}

export function Catalogue() {
  const v = useCloister();
  if (!v.providers.loaded) return <Loading label="Reading the providers…" />;
  const add = (
    <LinkAction to={hrefFor('providers', 'new')} variant="contained" icon="mdi:plus" reason={v.permissions.manageProviders === false ? PROVIDER_REASON : null}>
      Add a provider
    </LinkAction>
  );
  return (
    <Page title="Providers" subtitle="Where the nodes of hosted clusters can run. One cluster can mix the built-in ones." actions={add}>
      <ListProblem list={v.providers} what="the node providers" />
      {!v.providers.error && (
        <Panel dense>
          {v.providers.items.length ? (
            <Box component="ul" aria-label="Providers" sx={{ listStyle: 'none', m: 0, p: 0 }}>
              {sortProviders(v.providers.items).map(p => (
                <Row key={p.metadata.name} p={p} />
              ))}
            </Box>
          ) : (
            <Empty icon="mdi:puzzle-outline" title="No providers">
              Cloister normally brings three: virtual machines, pods and physical machines. Its controller may still be starting.
            </Empty>
          )}
        </Panel>
      )}
      <Panel title="Clouds and other machines">
        <Box sx={{ maxWidth: '75ch' }}>
          Nodes can also run in a cloud, such as AWS or Google Cloud: install its Cluster API provider in this cluster, then describe it to Cloister with one object. Its settings become a form here by themselves. <RLink to={hrefFor('providers', 'new')}>Start from an example</RLink>
        </Box>
      </Panel>
    </Page>
  );
}
