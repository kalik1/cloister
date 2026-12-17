/*
 * Controls of Cloister's forms on top of src/ui/form.tsx: a select with a
 * name for screen readers, a switch that says what it does, a stepper for
 * counts, an amount (memory, disk), a part that opens, and the lines that
 * list what is wrong.
 */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import FormControlLabel from '@mui/material/FormControlLabel';
import MenuItem from '@mui/material/MenuItem';
import Switch from '@mui/material/Switch';
import TextField from '@mui/material/TextField';
import React from 'react';
import { bytes } from '../../model/format';
import { FieldProblem } from '../../model/poolSpec';
import { quantity } from '../../model/schemaForm';
import { IconAction, Notice } from '../../ui/kit';
import { focusRing } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';

export interface PickOption {
  value: string;
  label: React.ReactNode;
  disabled?: boolean;
}

/** A select. `empty` is the choice of the default, in words. */
export function Pick({ label, value, onChange, options, empty, id, width = 360, disabled }: { label: string; value: string | undefined; onChange: (v: string | undefined) => void; options: PickOption[]; empty?: string; id?: string; width?: number; disabled?: boolean }) {
  // A value that is not offered any more (a storage class that was deleted) stays visible instead of reading as empty.
  const known = !value || options.some(o => o.value === value);
  return (
    <TextField
      id={id}
      select
      size="small"
      value={value ?? ''}
      disabled={disabled}
      onChange={e => onChange(e.target.value || undefined)}
      SelectProps={{ displayEmpty: empty !== undefined, SelectDisplayProps: { 'aria-label': label } as React.HTMLAttributes<HTMLDivElement> }}
      sx={{ width: '100%', maxWidth: width }}
    >
      {empty !== undefined && <MenuItem value="">{empty}</MenuItem>}
      {!known && <MenuItem value={value}>{value} (not found here)</MenuItem>}
      {options.map(o => (
        <MenuItem key={o.value} value={o.value} disabled={o.disabled}>
          {o.label}
        </MenuItem>
      ))}
    </TextField>
  );
}

/** A switch with its name, what it does, and why it is off when it cannot be used. */
export function Check({ label, help, checked, onChange, reason }: { label: string; help?: React.ReactNode; checked: boolean; onChange: (v: boolean) => void; reason?: string | null }) {
  const t = useTokens();
  return (
    <FormControlLabel
      disabled={!!reason}
      control={<Switch size="small" checked={checked} onChange={e => onChange(e.target.checked)} />}
      sx={{ alignItems: 'flex-start', m: 0, gap: 1, py: 0.75, display: 'flex', '& .MuiFormControlLabel-label': { minWidth: 0 } }}
      label={
        <Box>
          <Box sx={{ fontSize: t.type.body, fontWeight: 600, lineHeight: 1.6 }}>{label}</Box>
          {(reason || help) && <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '75ch' }}>{reason ?? help}</Box>}
        </Box>
      }
    />
  );
}

/** A count with minus and plus. An empty field is `undefined` while somebody types. */
export function Stepper({ label, value, onChange, min = 0, max = 500, id, disabled }: { label: string; value: number | undefined; onChange: (v: number | undefined) => void; min?: number; max?: number; id?: string; disabled?: boolean }) {
  const step = (d: number) => onChange(Math.max(min, Math.min(max, (value ?? min) + d)));
  return (
    <Box role="group" aria-label={label} sx={{ display: 'inline-flex', alignItems: 'center', gap: 0.5 }}>
      <IconAction icon="mdi:minus" label={`One less: ${label}`} onClick={() => step(-1)} disabled={disabled || (value ?? min) <= min} />
      <TextField
        id={id}
        size="small"
        type="number"
        value={value ?? ''}
        disabled={disabled}
        onChange={e => {
          const n = parseInt(e.target.value, 10);
          onChange(isFinite(n) ? n : undefined);
        }}
        inputProps={{ min, max, 'aria-label': label, style: { textAlign: 'center' } }}
        sx={{ width: 88 }}
      />
      <IconAction icon="mdi:plus" label={`One more: ${label}`} onClick={() => step(1)} disabled={disabled || (value ?? min) >= max} />
    </Box>
  );
}

/** An amount of memory or disk ("4Gi"), with common ones a click away and how it reads. */
export function Amount({ label, value, onChange, presets = [], placeholder, id }: { label: string; value: string | undefined; onChange: (v: string | undefined) => void; presets?: string[]; placeholder?: string; id?: string }) {
  const t = useTokens();
  const n = quantity(value ?? placeholder);
  return (
    <Box sx={{ display: 'flex', alignItems: 'center', gap: 1, flexWrap: 'wrap' }}>
      <TextField
        id={id}
        size="small"
        value={value ?? ''}
        placeholder={placeholder}
        onChange={e => onChange(e.target.value.trim() || undefined)}
        inputProps={{ spellCheck: false, 'aria-label': label, style: { fontFamily: t.font.mono } }}
        sx={{ width: 130 }}
      />
      {presets.map(p => (
        <Box
          key={p}
          component="button"
          type="button"
          aria-pressed={(value ?? placeholder) === p}
          onClick={() => onChange(p)}
          sx={{
            all: 'unset',
            cursor: 'pointer',
            px: 1,
            py: 0.25,
            borderRadius: `${t.radius.chip}px`,
            fontSize: t.type.small,
            border: `1px solid ${(value ?? placeholder) === p ? t.accent : t.rule}`,
            color: (value ?? placeholder) === p ? t.accent : t.text,
            ...focusRing(t, 1),
          }}
        >
          {p}
        </Box>
      ))}
      {n !== null && n >= 1024 && (
        <Box component="span" sx={{ fontSize: t.type.small, color: t.muted }}>
          {bytes(n)}
          {value ? '' : ', the default'}
        </Box>
      )}
    </Box>
  );
}

/** A part that opens and closes. It opens on its own while something in it is wrong. */
export function More({ label, children, problems = 0, initial = false }: { label: string; children: React.ReactNode; problems?: number; initial?: boolean }) {
  const t = useTokens();
  const [open, setOpen] = React.useState(initial);
  const id = React.useId();
  const shown = open || problems > 0;
  return (
    <Box sx={{ mt: 1 }}>
      <Box
        component="button"
        type="button"
        aria-expanded={shown}
        aria-controls={id}
        onClick={() => setOpen(!shown)}
        sx={{ all: 'unset', cursor: 'pointer', display: 'inline-flex', alignItems: 'center', gap: 0.5, fontSize: t.type.body, fontWeight: 600, color: t.accent, py: 0.5, ...focusRing(t) }}
      >
        <Icon icon={shown ? 'mdi:chevron-down' : 'mdi:chevron-right'} width={18} />
        {label}
      </Box>
      <Box id={id} hidden={!shown} sx={{ pl: { sm: 1 } }}>
        {shown && children}
      </Box>
    </Box>
  );
}

/** Warnings (they stop nothing) and, when asked, what stops the change. */
export function ProblemNotice({ problems, title = 'Before you go on' }: { problems: FieldProblem[]; title?: string }) {
  const warns = problems.filter(p => p.warn);
  if (!warns.length) return null;
  return (
    <Notice tone="warn" title={title}>
      {warns.map((p, i) => (
        <p key={i}>{p.text}</p>
      ))}
    </Notice>
  );
}
