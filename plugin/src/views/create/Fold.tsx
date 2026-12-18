/* A part of a long form: closed it shows its title and what is set there, open its fields. */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import React from 'react';
import { count } from '../../model/format';
import { Notice } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { focusRing } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';

// The browser keeps clicks, keys and the tab order out of an inert part, whatever the controls inside are made of.
const INERT = { inert: '' } as React.HTMLAttributes<HTMLDivElement>;

/** `locked`: why the reader cannot change this part. Its fields stay readable and take no input. */
export function Fold({ title, summary, problems = 0, initial = false, locked, children }: { title: string; summary: React.ReactNode; problems?: number; initial?: boolean; locked?: string | null; children: React.ReactNode }) {
  const t = useTokens();
  const [open, setOpen] = React.useState(initial);
  const id = React.useId();
  return (
    <Box component="section" sx={{ borderTop: `1px solid ${t.rule}`, '&:first-of-type': { borderTop: 'none' } }}>
      <Box component="h3" sx={{ m: 0 }}>
        <Box
          component="button"
          type="button"
          aria-expanded={open}
          aria-controls={id}
          onClick={() => setOpen(!open)}
          sx={{ all: 'unset', boxSizing: 'border-box', width: '100%', cursor: 'pointer', display: 'flex', alignItems: 'center', gap: 1.25, px: 2, py: 1.25, '&:hover': { background: t.hover }, ...focusRing(t, -2) }}
        >
          <Icon icon={open ? 'mdi:chevron-down' : 'mdi:chevron-right'} width={18} style={{ flex: 'none', color: t.muted }} />
          <Box sx={{ fontSize: t.type.section, fontWeight: 600, flex: { xs: '1 1 auto', sm: '0 0 220px' } }}>{title}</Box>
          <Box sx={{ flex: 1, minWidth: 0, fontSize: t.type.small, fontWeight: 400, color: t.muted, display: { xs: 'none', sm: 'block' }, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{summary}</Box>
          {locked && <Icon icon="mdi:lock-outline" width={16} aria-label="Locked" style={{ flex: 'none', color: t.muted }} />}
          {problems > 0 && <StateLabel tone="err">{count(problems, 'thing')} to fix</StateLabel>}
        </Box>
      </Box>
      <Box id={id} hidden={!open} sx={{ px: 2, pb: 2, pl: { sm: 5.5 } }}>
        {open && locked && <Notice title="You can read this part, not change it">{locked}</Notice>}
        {open && (locked ? <Box {...INERT} sx={{ opacity: 0.7 }}>{children}</Box> : children)}
      </Box>
    </Box>
  );
}
