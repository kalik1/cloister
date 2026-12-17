/*
 * For a role that cannot list hosted clusters but has rights on some of
 * them (spec.access): open one by its name. The browser remembers it.
 */

import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import React from 'react';
import { useCloister } from '../../api/context';
import { clusterNameProblem } from '../../model/names';
import { clusterHref, useNav } from '../../shell/nav';
import { Action, IconAction, Mono, Notice, RLink } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';

export function OpenByName() {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const [name, setName] = React.useState('');
  const problem = name ? clusterNameProblem(name) : null;
  const unread = v.known.names.filter(n => !v.clusters.items.some(c => c.metadata.name === n));
  return (
    <Notice tone="idle" icon="mdi:lock-outline" title="Your role cannot list every hosted cluster">
      <p>If someone gave you access to a cluster, open it by its name. This browser remembers it. To see them all, ask for the cloister-viewer role.</p>
      <Box
        component="form"
        onSubmit={(e: React.FormEvent) => {
          e.preventDefault();
          if (!name || problem) return;
          v.known.add(name);
          nav.push(clusterHref(name));
        }}
        sx={{ display: 'flex', gap: 1, alignItems: 'flex-start', flexWrap: 'wrap', mt: 1 }}
      >
        <TextField size="small" label="Name of the cluster" value={name} onChange={e => setName(e.target.value.trim())} error={!!problem} helperText={problem ?? undefined} inputProps={{ spellCheck: false }} />
        <Action type="submit" variant="contained" disabled={!name || !!problem} sx={{ mt: 0.5 }}>
          Open it
        </Action>
      </Box>
      {v.known.names.length > 0 && (
        <Box component="ul" aria-label="Clusters opened by name" sx={{ listStyle: 'none', m: 0, p: 0, mt: 1.5, display: 'flex', flexWrap: 'wrap', gap: 1 }}>
          {v.known.names.map(n => (
            <Box component="li" key={n} sx={{ display: 'inline-flex', alignItems: 'center', border: `1px solid ${t.rule}`, borderRadius: `${t.radius.chip}px`, pl: 1 }}>
              <RLink to={clusterHref(n)}>
                <Mono>{n}</Mono>
              </RLink>
              {v.clusters.loaded && unread.includes(n) && <Box sx={{ ml: 0.75, fontSize: t.type.small, color: t.muted }}>cannot be read</Box>}
              <IconAction icon="mdi:close" size={14} label={`Forget ${n}`} onClick={() => v.known.remove(n)} />
            </Box>
          ))}
        </Box>
      )}
    </Notice>
  );
}
