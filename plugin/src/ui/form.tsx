/*
 * Form controls: a field has a label in plain words, help, the Kubernetes
 * field name when the Kubernetes details switch is on, and its problem.
 * Controls edit plain values; the form maps them to the object.
 */

import Autocomplete from '@mui/material/Autocomplete';
import Box from '@mui/material/Box';
import FormControlLabel from '@mui/material/FormControlLabel';
import MenuItem from '@mui/material/MenuItem';
import Radio from '@mui/material/Radio';
import Switch from '@mui/material/Switch';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import yaml from 'js-yaml';
import React from 'react';
import { goDurationWords, parseGoDuration } from '../model/format';
import { useSettings } from '../shell/settings';
import { IconAction, Mono } from './kit';
import { useTokens } from './useTokens';

/** A labelled field: label, the Kubernetes field name (details on), help, the control, its problem. */
export function Field({ label, field, help, problem, children, id }: { label: string; field?: string; help?: React.ReactNode; problem?: string | null; children: React.ReactNode; id?: string }) {
  const t = useTokens();
  const [settings] = useSettings();
  return (
    <Box sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', md: 'minmax(180px, 240px) minmax(0, 1fr)' }, columnGap: 2, rowGap: 0.5, py: 1 }}>
      <Box sx={{ pt: { md: 0.75 } }}>
        <Typography component="label" htmlFor={id} sx={{ fontSize: t.type.body, fontWeight: 600, display: 'block' }}>
          {label}
        </Typography>
        {settings.details && field && (
          <Box sx={{ fontSize: t.type.small, color: t.muted }}>
            <Mono>{field}</Mono>
          </Box>
        )}
      </Box>
      <Box sx={{ minWidth: 0 }}>
        {children}
        {help && <Box sx={{ fontSize: t.type.small, color: t.muted, mt: 0.5, maxWidth: '75ch' }}>{help}</Box>}
        {problem && (
          <Box role="alert" sx={{ fontSize: t.type.small, color: 'error.main', mt: 0.5 }}>
            {problem}
          </Box>
        )}
      </Box>
    </Box>
  );
}

/** A section of a full form: a heading and its fields, a hairline above. */
/** A numbered question of a simple flow (New cluster, Add a node pool). */
export function Step({ n, title, children }: { n: number; title: string; children: React.ReactNode }) {
  const t = useTokens();
  return (
    <Box component="section" aria-label={title} sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', md: '32px minmax(0, 1fr)' }, gap: 1.5 }}>
      <Box
        aria-hidden
        sx={{ display: { xs: 'none', md: 'flex' }, width: 28, height: 28, borderRadius: '50%', alignItems: 'center', justifyContent: 'center', border: `1.5px solid ${t.rule}`, fontWeight: 700, fontSize: t.type.small, color: t.muted }}
      >
        {n}
      </Box>
      <Box sx={{ minWidth: 0 }}>
        <Box component="h2" sx={{ m: 0, mb: 1, fontSize: t.type.section, fontWeight: 600 }}>
          {title}
        </Box>
        {children}
      </Box>
    </Box>
  );
}

export function FormSection({ title, intro, children, id }: { title: string; intro?: React.ReactNode; children: React.ReactNode; id?: string }) {
  const t = useTokens();
  return (
    <Box component="fieldset" id={id} sx={{ border: 'none', borderTop: `1px solid ${t.rule}`, m: 0, p: 0, pt: 1.5, mt: 1.5, minWidth: 0 }}>
      <Typography component="legend" sx={{ fontSize: t.type.section, fontWeight: 600, p: 0, float: 'left', width: '100%' }}>
        {title}
      </Typography>
      {intro && <Typography sx={{ clear: 'both', fontSize: t.type.body, color: t.muted, maxWidth: '75ch', pt: 0.5 }}>{intro}</Typography>}
      <Box sx={{ clear: 'both' }}>{children}</Box>
    </Box>
  );
}

export function TextInput({ value, onChange, placeholder, id, mono, width = 360, disabled }: { value: string | undefined; onChange: (v: string | undefined) => void; placeholder?: string; id?: string; mono?: boolean; width?: number | string; disabled?: boolean }) {
  const t = useTokens();
  return (
    <TextField
      id={id}
      size="small"
      value={value ?? ''}
      placeholder={placeholder}
      disabled={disabled}
      onChange={e => onChange(e.target.value === '' ? undefined : e.target.value)}
      inputProps={{ spellCheck: false, style: mono ? { fontFamily: t.font.mono } : undefined }}
      sx={{ width: '100%', maxWidth: width }}
    />
  );
}

export function NumberInput({ value, onChange, id, min = 1 }: { value: number | undefined; onChange: (v: number | undefined) => void; id?: string; min?: number }) {
  return (
    <TextField
      id={id}
      size="small"
      type="number"
      value={value ?? ''}
      inputProps={{ min }}
      onChange={e => {
        const n = parseInt(e.target.value, 10);
        onChange(isFinite(n) ? n : undefined);
      }}
      sx={{ width: 140 }}
    />
  );
}

/** A Go duration ("720h", "30m"), with what it means in words and presets. */
export function DurationInput({ value, onChange, id, presets, placeholder }: { value: string | undefined; onChange: (v: string | undefined) => void; id?: string; presets?: { label: string; value: string }[]; placeholder?: string }) {
  const t = useTokens();
  const ms = value ? parseGoDuration(value) : null;
  return (
    <Box sx={{ display: 'flex', alignItems: 'center', gap: 1, flexWrap: 'wrap' }}>
      <TextField
        id={id}
        size="small"
        value={value ?? ''}
        placeholder={placeholder}
        onChange={e => onChange(e.target.value.trim() === '' ? undefined : e.target.value.trim())}
        inputProps={{ spellCheck: false, style: { fontFamily: t.font.mono } }}
        sx={{ width: 150 }}
      />
      {presets?.map(p => (
        <Box
          key={p.value}
          component="button"
          type="button"
          aria-pressed={value === p.value}
          onClick={() => onChange(p.value)}
          sx={{
            all: 'unset',
            cursor: 'pointer',
            px: 1,
            py: 0.25,
            borderRadius: '2px',
            fontSize: t.type.small,
            border: `1px solid ${value === p.value ? t.accent : t.rule}`,
            color: value === p.value ? t.accent : t.text,
            '&:focus-visible': { outline: `2px solid ${t.focus}`, outlineOffset: 1 },
          }}
        >
          {p.label}
        </Box>
      ))}
      <Box component="span" sx={{ fontSize: t.type.small, color: value && ms === null ? 'error.main' : t.muted }}>
        {!value ? '' : ms === null ? 'Not a duration: write it as 720h, 30m or 1h30m' : goDurationWords(value)}
      </Box>
    </Box>
  );
}

/** A list of strings (names, resources): type and Enter, or pick from `options`. */
export function ListInput({ value, onChange, options = [], placeholder, id, mono = true }: { value: string[] | undefined; onChange: (v: string[] | undefined) => void; options?: string[]; placeholder?: string; id?: string; mono?: boolean }) {
  const t = useTokens();
  return (
    <Autocomplete
      multiple
      freeSolo
      id={id}
      size="small"
      options={options}
      value={value ?? []}
      onChange={(_e, v) => onChange((v as string[]).length ? (v as string[]).map(s => s.trim()).filter(Boolean) : undefined)}
      renderInput={params => <TextField {...params} placeholder={(value ?? []).length ? undefined : placeholder} inputProps={{ ...params.inputProps, spellCheck: false }} />}
      sx={{ maxWidth: 560, '& .MuiChip-label': { fontFamily: mono ? t.font.mono : undefined, fontSize: t.type.small } }}
    />
  );
}

/** Not set (the default), yes or no, for an optional boolean. */
export function TriState({ value, onChange, defaultWords, id, yes = 'Yes', no = 'No' }: { value: boolean | null | undefined; onChange: (v: boolean | undefined) => void; defaultWords: string; id?: string; yes?: string; no?: string }) {
  return (
    <TextField
      id={id}
      select
      size="small"
      value={value === true ? 'y' : value === false ? 'n' : ''}
      onChange={e => onChange(e.target.value === 'y' ? true : e.target.value === 'n' ? false : undefined)}
      SelectProps={{ displayEmpty: true }}
      sx={{ minWidth: 260 }}
    >
      <MenuItem value="">{defaultWords}</MenuItem>
      <MenuItem value="y">{yes}</MenuItem>
      <MenuItem value="n">{no}</MenuItem>
    </TextField>
  );
}

export function SelectInput({ value, onChange, options, id, empty }: { value: string | undefined; onChange: (v: string | undefined) => void; options: { value: string; label: React.ReactNode; disabled?: boolean }[]; id?: string; empty?: string }) {
  return (
    <TextField id={id} select size="small" value={value ?? ''} onChange={e => onChange(e.target.value || undefined)} SelectProps={{ displayEmpty: !!empty }} sx={{ minWidth: 260 }}>
      {empty !== undefined && <MenuItem value="">{empty}</MenuItem>}
      {options.map(o => (
        <MenuItem key={o.value} value={o.value} disabled={o.disabled}>
          {o.label}
        </MenuItem>
      ))}
    </TextField>
  );
}

/** Key/value pairs (labels, annotations, ordered resources). */
export function KeyValueInput({ value, onChange, keyLabel = 'Key', valueLabel = 'Value', id }: { value: Record<string, string> | undefined; onChange: (v: Record<string, string> | undefined) => void; keyLabel?: string; valueLabel?: string; id?: string }) {
  const t = useTokens();
  const rows = Object.entries(value ?? {});
  const [draft, setDraft] = React.useState<[string, string]>(['', '']);
  const set = (entries: [string, string][]) => onChange(entries.length ? Object.fromEntries(entries) : undefined);
  const add = () => {
    if (!draft[0].trim()) return;
    set([...rows.filter(([k]) => k !== draft[0].trim()), [draft[0].trim(), draft[1]]]);
    setDraft(['', '']);
  };
  return (
    <Box id={id} sx={{ display: 'flex', flexDirection: 'column', gap: 0.75, maxWidth: 640 }}>
      {rows.map(([k, val]) => (
        <Box key={k} sx={{ display: 'flex', gap: 1, alignItems: 'center' }}>
          <Box sx={{ flex: 1, minWidth: 0, fontFamily: t.font.mono, fontSize: t.type.small, overflowWrap: 'anywhere' }}>{k}</Box>
          <TextField size="small" value={val} onChange={e => set(rows.map(([kk, vv]) => [kk, kk === k ? e.target.value : vv]))} inputProps={{ 'aria-label': `${valueLabel} of ${k}`, spellCheck: false }} sx={{ flex: 1 }} />
          <IconAction icon="mdi:close" label={`Remove ${k}`} onClick={() => set(rows.filter(([kk]) => kk !== k))} />
        </Box>
      ))}
      <Box sx={{ display: 'flex', gap: 1, alignItems: 'center' }}>
        <TextField size="small" placeholder={keyLabel} value={draft[0]} onChange={e => setDraft([e.target.value, draft[1]])} inputProps={{ 'aria-label': keyLabel, spellCheck: false }} sx={{ flex: 1 }} />
        <TextField
          size="small"
          placeholder={valueLabel}
          value={draft[1]}
          onChange={e => setDraft([draft[0], e.target.value])}
          onKeyDown={e => e.key === 'Enter' && (e.preventDefault(), add())}
          // A pair typed in full is kept when the field is left, not only with Enter or +.
          onBlur={() => draft[0].trim() && draft[1].trim() && add()}
          inputProps={{ 'aria-label': valueLabel, spellCheck: false }}
          sx={{ flex: 1 }}
        />
        <IconAction icon="mdi:plus" label="Add" onClick={add} disabled={!draft[0].trim()} />
      </Box>
    </Box>
  );
}

/**
 * A YAML value (a subtree of the object); invalid YAML is reported and not
 * applied. What the user types stays as typed (comments, spacing, a key
 * still without its value): the draft is replaced only when the value
 * changes from outside, not when the parent hands back what this input
 * just emitted, normalised or not.
 */
export function YamlInput({ value, onChange, id, rows = 8, label, disabled }: { value: unknown; onChange: (v: unknown) => void; id?: string; rows?: number; label: string; disabled?: boolean }) {
  const t = useTokens();
  const text = React.useMemo(() => (value === undefined ? '' : yaml.dump(value, { lineWidth: 120, noRefs: true })), [value]);
  const [draft, setDraft] = React.useState(text);
  const [err, setErr] = React.useState<string | null>(null);
  // Set by a keystroke, for the one commit it causes: the value that commit brings is the parent's answer to it.
  const own = React.useRef(false);
  React.useEffect(() => {
    if (!own.current) setDraft(text);
  }, [text]);
  React.useEffect(() => {
    own.current = false;
  });
  return (
    <Box>
      <TextField
        id={id}
        multiline
        minRows={rows}
        fullWidth
        disabled={disabled}
        value={draft}
        onChange={e => {
          setDraft(e.target.value);
          try {
            const v = e.target.value.trim() ? yaml.load(e.target.value) : undefined;
            setErr(null);
            own.current = true;
            onChange(v === null ? undefined : v);
          } catch (x) {
            setErr((x as Error).message.split('\n')[0]);
          }
        }}
        inputProps={{ 'aria-label': label, spellCheck: false, style: { fontFamily: t.font.mono, fontSize: t.type.small } }}
      />
      {err && (
        <Box role="alert" sx={{ fontSize: t.type.small, color: 'error.main', mt: 0.5 }}>
          Not valid YAML, not applied: {err}
        </Box>
      )}
    </Box>
  );
}

export interface Choice<T extends string> {
  value: T;
  title: string;
  text?: React.ReactNode;
  /** Why it cannot be chosen now. */
  reason?: string | null;
  extra?: React.ReactNode;
}

/** Radio rows: a title, what it means, and why it is off when it is. */
export function RadioRows<T extends string>({ value, onChange, choices, name, label }: { value: T | undefined; onChange: (v: T) => void; choices: Choice<T>[]; name: string; label: string }) {
  const t = useTokens();
  return (
    <Box role="radiogroup" aria-label={label} sx={{ display: 'flex', flexDirection: 'column', border: `1px solid ${t.rule}`, borderRadius: `${t.radius.panel}px`, background: t.surface }}>
      {choices.map((c, i) => {
        const on = value === c.value;
        return (
          <FormControlLabel
            key={c.value}
            value={c.value}
            disabled={!!c.reason}
            control={<Radio name={name} checked={on} onChange={() => onChange(c.value)} sx={{ mt: -0.5 }} />}
            sx={{
              m: 0,
              px: 1.5,
              py: 1,
              alignItems: 'flex-start',
              borderTop: i ? `1px solid ${t.rule}` : 'none',
              background: on ? t.selected : 'transparent',
              '& .MuiFormControlLabel-label': { flex: 1, minWidth: 0 },
            }}
            label={
              <Box sx={{ pt: 0.5 }}>
                <Box sx={{ fontSize: t.type.body, fontWeight: 600 }}>{c.title}</Box>
                {c.text && <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '75ch' }}>{c.text}</Box>}
                {c.reason && <Box sx={{ fontSize: t.type.small, color: 'warning.main', mt: 0.25 }}>{c.reason}</Box>}
                {on && c.extra && <Box sx={{ mt: 1 }}>{c.extra}</Box>}
              </Box>
            }
          />
        );
      })}
    </Box>
  );
}

/** The Kubernetes details switch: field names next to the words. */
export function DetailsSwitch() {
  const t = useTokens();
  const [settings, update] = useSettings();
  return (
    <FormControlLabel
      control={<Switch size="small" checked={settings.details} onChange={e => update({ details: e.target.checked })} />}
      label={<Box sx={{ fontSize: t.type.body }}>Kubernetes details</Box>}
    />
  );
}
