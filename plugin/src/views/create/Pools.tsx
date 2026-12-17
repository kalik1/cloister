/* The pools of a new cluster in the full form: more than one, each with every setting. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { ClusterDraft } from '../../model/clusterSpec';
import { count } from '../../model/format';
import { blocking, FieldProblem, freeName, newPool, problemOf } from '../../model/poolSpec';
import { NodePool } from '../../model/types';
import { Field, TextInput } from '../../ui/form';
import { Action, Panel, SectionTitle } from '../../ui/kit';
import { PoolForm } from '../pools/PoolForm';
import { firstUsable, ProviderCards } from '../pools/providers';
import { Fold } from './Fold';

export function DraftPools({ draft, onChange, problems, skipFirst }: { draft: ClusterDraft; onChange: (pools: NodePool[]) => void; problems: FieldProblem[][]; skipFirst?: boolean }) {
  const v = useCloister();
  const put = (i: number, p: NodePool) => onChange(draft.pools.map((x, j) => (j === i ? p : x)));
  const name = draft.cluster.metadata.name;
  const names = draft.pools.map(p => p.metadata.name);
  const add = () => {
    const provider = firstUsable(v.providers.items, draft.cluster);
    if (provider) onChange([...draft.pools, newPool({ cluster: name, provider: provider.metadata.name, name: freeName('workers', names), replicas: 1, sshAuthorizedKeys: v.config?.spec?.defaults?.sshAuthorizedKeys })]);
  };
  const shown = draft.pools.map((p, i) => ({ p, i })).filter(x => !skipFirst || x.i > 0);
  return (
    <Box>
      <SectionTitle
        actions={
          <Action icon="mdi:plus" onClick={add} reason={firstUsable(v.providers.items, draft.cluster) ? null : 'No provider can be used now'}>
            Add a pool
          </Action>
        }
      >
        {skipFirst ? 'More pools' : 'Pools'}
      </SectionTitle>
      <Box sx={{ mt: 1 }}>
        {shown.length ? (
          <Panel dense>
            {shown.map(({ p, i }) => {
              const provider = v.providers.items.find(x => x.metadata.name === p.spec.provider);
              const bad = problems[i] ?? [];
              return (
                <Fold key={i} title={p.metadata.name || `Pool ${i + 1}`} summary={`${count(p.spec.replicas ?? 1, 'node')} of ${provider?.spec.displayName ?? p.spec.provider}`} problems={blocking(bad).length} initial={i > 0}>
                  <Field id={`draft-pool-${i}`} label="Name" field="metadata.name" problem={problemOf(bad, 'metadata.name')}>
                    <TextInput id={`draft-pool-${i}`} value={p.metadata.name} onChange={x => put(i, { ...p, metadata: { ...p.metadata, name: (x ?? '').trim() } })} mono />
                  </Field>
                  <ProviderCards name={`draft-pool-provider-${i}`} value={p.spec.provider} cluster={draft.cluster} onChange={x => put(i, { ...p, spec: { ...p.spec, provider: x.metadata.name, parameters: undefined } })} />
                  {problemOf(bad, 'provider') && (
                    <Box role="alert" sx={{ color: 'error.main', mt: 1 }}>
                      {problemOf(bad, 'provider')}
                    </Box>
                  )}
                  <PoolForm pool={p} onChange={x => put(i, x)} provider={provider} cluster={draft.cluster} problems={bad} brief idPrefix={`draft-pool-${i}`} />
                  {draft.pools.length > 1 && (
                    <Action icon="mdi:trash-can-outline" color="error" onClick={() => onChange(draft.pools.filter((_, j) => j !== i))} sx={{ mt: 1 }}>
                      Leave this pool out
                    </Action>
                  )}
                </Fold>
              );
            })}
          </Panel>
        ) : (
          <Box>One pool is enough to start. Add another for nodes of a different size or place.</Box>
        )}
      </Box>
    </Box>
  );
}
