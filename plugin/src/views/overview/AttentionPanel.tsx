/*
 * What needs attention (src/model/attention.ts), worst first, each with
 * the page that fixes it. Used by the Overview and by a cluster's page.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { Attention } from '../../model/attention';
import { hrefFor } from '../../shell/nav';
import { LinkAction, Panel } from '../../ui/kit';
import { Glyph } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';

const FIRST = 8;

export function AttentionPanel({ items, quiet = 'Nothing needs attention.' }: { items: Attention[]; quiet?: string }) {
  const t = useTokens();
  const [all, setAll] = React.useState(false);
  // Notes (an upgrade that is out) are in the list, but do not count: the top bar says the same number.
  const urgent = items.filter(a => a.tone !== 'idle').length;
  const shown = all ? items : items.slice(0, FIRST);
  return (
    <Panel title={urgent ? `Needs attention (${urgent})` : items.length ? 'Good to know' : 'Needs attention'} dense>
      {!items.length ? (
        <Box sx={{ px: 2, py: 2, color: t.muted, fontSize: t.type.body, display: 'flex', gap: 1, alignItems: 'center' }}>
          <Glyph tone="ok" size={10} /> {quiet}
        </Box>
      ) : (
        <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0 }}>
          {shown.map((a, i) => (
            <Box component="li" key={a.key} sx={{ display: 'flex', gap: 1.5, alignItems: 'flex-start', px: 2, py: 1.25, borderTop: i ? `1px solid ${t.rule}` : 'none', flexWrap: { xs: 'wrap', sm: 'nowrap' } }}>
              <Box sx={{ pt: 0.5 }}>
                <Glyph tone={a.tone} size={10} title={a.tone === 'err' ? 'Broken' : a.tone === 'warn' ? 'Needs a look' : 'Note'} />
              </Box>
              {/* On a phone the fix goes under the text: beside it, it would squeeze the text into a narrow column. */}
              <Box sx={{ flex: 1, minWidth: { xs: 'calc(100% - 24px)', sm: 0 } }}>
                <Box sx={{ fontSize: t.type.body, fontWeight: 600, overflowWrap: 'anywhere' }}>{a.title}</Box>
                {a.detail && <Box sx={{ fontSize: t.type.small, color: t.muted, mt: 0.25, overflowWrap: 'anywhere', maxWidth: '75ch' }}>{a.detail}</Box>}
              </Box>
              {a.fix && (
                <LinkAction to={hrefFor(a.fix.view, a.fix.a, a.fix.b, a.fix.c)} sx={{ flex: 'none', ml: { xs: '22px', sm: 0 } }}>
                  {a.fix.label}
                </LinkAction>
              )}
            </Box>
          ))}
          {items.length > shown.length && (
            <Box component="li" sx={{ px: 2, py: 1, borderTop: `1px solid ${t.rule}` }}>
              <Box component="button" onClick={() => setAll(true)} sx={{ all: 'unset', cursor: 'pointer', color: t.accent, fontWeight: 600, fontSize: t.type.body, '&:focus-visible': { outline: `2px solid ${t.focus}` } }}>
                Show all {items.length}
              </Box>
            </Box>
          )}
        </Box>
      )}
    </Panel>
  );
}
