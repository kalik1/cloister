/*
 * The global search in the top bar: clusters, pools, nodes, hosts, boot
 * media and providers (src/model/search.ts). "/" puts the cursor in it
 * from anywhere in Cloister; arrows and Enter open a result, Escape
 * empties it.
 */

import { Icon } from '@iconify/react';
import Autocomplete from '@mui/material/Autocomplete';
import Box from '@mui/material/Box';
import InputAdornment from '@mui/material/InputAdornment';
import TextField from '@mui/material/TextField';
import React from 'react';
import { useCloister } from '../api/context';
import { Hit, KIND_WORDS, search } from '../model/search';
import { Glyph } from '../ui/Mark';
import { useTokens } from '../ui/useTokens';
import { clusterHref, hostHref, mediaHref, poolHref, providerHref, useNav } from './nav';

export function hitHref(h: Hit): string {
  switch (h.kind) {
    case 'cluster':
      return clusterHref(h.name, h.name === 'new' ? 'summary' : undefined);
    case 'pool':
      return poolHref(h.cluster!, h.name);
    case 'machine':
      return clusterHref(h.cluster!, 'nodes', h.name);
    case 'host':
      return hostHref(h.name);
    case 'media':
      return mediaHref(h.name);
    case 'provider':
      return providerHref(h.name);
  }
}

/** True while the user types somewhere: "/" belongs to the text then. */
const typing = (e: KeyboardEvent) => !!(e.target as HTMLElement | null)?.closest?.('input, textarea, select, [contenteditable=true], .monaco-editor');

export function GlobalSearch() {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const [q, setQ] = React.useState('');
  const input = React.useRef<HTMLInputElement>(null);
  React.useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || typing(e)) return;
      e.preventDefault();
      input.current?.focus();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);
  const hits = React.useMemo(
    () => search(q, { clusters: v.clusters.items, pools: v.pools.items, hosts: v.hosts.items, media: v.media.items, providers: v.providers.items }),
    [q, v.clusters, v.pools, v.hosts, v.media, v.providers]
  );
  return (
    <Autocomplete<Hit, false, false, true>
      freeSolo
      size="small"
      options={hits}
      filterOptions={x => x}
      getOptionLabel={o => (typeof o === 'string' ? o : o.title)}
      isOptionEqualToValue={(a, b) => a.key === b.key}
      inputValue={q}
      onInputChange={(_e, text, why) => setQ(why === 'reset' ? '' : text)}
      value={null}
      autoHighlight
      onChange={(_e, hit) => {
        if (!hit || typeof hit === 'string') return;
        setQ('');
        input.current?.blur();
        const to = hitHref(hit);
        nav.push(to);
      }}
      renderOption={(props, h) => (
        <Box component="li" {...props} key={h.key} sx={{ display: 'flex', gap: 1, alignItems: 'center', fontSize: t.type.body }}>
          <Glyph tone={h.tone} size={9} title={h.state} />
          <Box sx={{ minWidth: 0, flex: 1 }}>
            <Box sx={{ fontWeight: 500, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{h.title}</Box>
            <Box sx={{ fontSize: t.type.small, color: t.muted }}>
              {KIND_WORDS[h.kind]} {h.detail}
            </Box>
          </Box>
        </Box>
      )}
      noOptionsText="Nothing found"
      renderInput={params => (
        <TextField
          {...params}
          inputRef={input}
          placeholder="Search"
          inputProps={{ ...params.inputProps, 'aria-label': 'Search clusters, nodes and hosts (press / to come here)', spellCheck: false }}
          InputProps={{
            ...params.InputProps,
            startAdornment: (
              <InputAdornment position="start">
                <Icon icon="mdi:magnify" width={17} style={{ color: t.muted }} />
              </InputAdornment>
            ),
          }}
          sx={{ '& .MuiInputBase-root': { fontSize: t.type.body, py: '2px !important' } }}
        />
      )}
      sx={{ width: { xs: '100%', sm: 260 } }}
    />
  );
}
