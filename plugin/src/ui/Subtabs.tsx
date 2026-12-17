/* A row of links that choose a part of a tab; each part has its own URL. */

import Box from '@mui/material/Box';
import React from 'react';
import { Link as RouterLink } from 'react-router-dom';
import { focusRing, tabular } from './tokens';
import { useTokens } from './useTokens';

export interface Subtab {
  id: string;
  label: string;
  to: string;
  count?: number;
}

export function Subtabs({ items, current, label }: { items: Subtab[]; current: string; label: string }) {
  const t = useTokens();
  return (
    <Box component="nav" aria-label={label} sx={{ display: 'flex', flexWrap: 'wrap', gap: 0.5 }}>
      {items.map(i => {
        const on = i.id === current;
        return (
          <Box
            key={i.id}
            component={RouterLink}
            to={i.to}
            aria-current={on ? 'page' : undefined}
            sx={{
              display: 'inline-flex',
              gap: 0.75,
              alignItems: 'center',
              px: 1.25,
              py: 0.5,
              borderRadius: `${t.radius.chip}px`,
              border: `1px solid ${on ? t.accent : t.rule}`,
              color: on ? t.accent : t.text,
              fontWeight: on ? 600 : 500,
              fontSize: t.type.body,
              textDecoration: 'none',
              background: on ? t.selected : t.surface,
              '&:hover': { background: t.hover },
              ...focusRing(t),
            }}
          >
            {i.label}
            {i.count !== undefined && <Box component="span" sx={{ color: t.muted, fontSize: t.type.small, ...tabular }}>{i.count}</Box>}
          </Box>
        );
      })}
    </Box>
  );
}
