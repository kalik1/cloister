/*
 * A provider's settings, drawn from its schema (src/model/schemaForm.ts).
 * A value left alone stays out of the object; its default shows as the
 * empty choice. Required settings that are empty are named by the label,
 * not shouted at while somebody is still typing.
 */

import Autocomplete from '@mui/material/Autocomplete';
import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import React from 'react';
import { useCloister } from '../../api/context';
import { allowedNetworks, allowedRuntimeClasses, fullNetwork, WHO_ALLOWS } from '../../model/allowed';
import { count } from '../../model/format';
import { hostsFor, ownLabels } from '../../model/hosts';
import { asIntOrString } from '../../model/poolSpec';
import { FormField, formFields, getAt, problemAt, quantity, Schema, SchemaProblem, setAt, validate, Values, valueWords } from '../../model/schemaForm';
import { HostedCluster } from '../../model/types';
import { hrefFor } from '../../shell/nav';
import { Field, KeyValueInput, ListInput, TextInput, YamlInput } from '../../ui/form';
import { Action, RLink } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { Amount, More, Pick } from './controls';
import { Names, useNetworks, useRuntimeClasses } from './useNetworks';

const EMPTY = 'Fill this in.';

export interface SchemaFormProps {
  schema: Schema | null | undefined;
  values: Values | undefined;
  onChange: (v: Values | undefined) => void;
  /** The hosted cluster the pool belongs to: for what is reserved to it. */
  cluster?: string;
  /** That cluster (or its draft): it says which networks and runtime classes its pools may name. Without it every one is offered. */
  host?: HostedCluster | null;
  /** What the caller knows to be wrong besides the schema, by path. */
  extra?: SchemaProblem[];
  /** Where the values live in the object, for the field names (details on). */
  fieldPrefix?: string;
}

export function SchemaForm({ schema, values, onChange, cluster = '', host, extra, fieldPrefix = 'spec.parameters' }: SchemaFormProps) {
  const t = useTokens();
  const fields = React.useMemo(() => formFields(schema), [schema]);
  const problems = React.useMemo(() => [...validate(schema, values ?? {}), ...(extra ?? [])], [schema, values, extra]);
  const set = (path: string[], v: unknown) => {
    const next = setAt(values, path, v);
    onChange(Object.keys(next).length ? next : undefined);
  };
  if (!fields.length) return <Box sx={{ fontSize: t.type.body, color: t.muted, py: 1 }}>This provider has no settings of its own.</Box>;
  const ctx: Ctx = { values, problems, set, cluster, host, fieldPrefix };
  return <FieldList fields={fields} ctx={ctx} />;
}

interface Ctx {
  values: Values | undefined;
  problems: SchemaProblem[];
  set: (path: string[], v: unknown) => void;
  cluster: string;
  host?: HostedCluster | null;
  fieldPrefix: string;
}

function FieldList({ fields, ctx }: { fields: FormField[]; ctx: Ctx }) {
  const main = fields.filter(f => !f.advanced);
  const more = fields.filter(f => f.advanced);
  return (
    <>
      {main.map(f => (
        <SchemaField key={f.key} f={f} ctx={ctx} />
      ))}
      {more.length > 0 && (
        <More label="More settings" problems={more.filter(f => problemAt(ctx.problems, f.path)).length}>
          {more.map(f => (
            <SchemaField key={f.key} f={f} ctx={ctx} />
          ))}
        </More>
      )}
    </>
  );
}

function SchemaField({ f, ctx }: { f: FormField; ctx: Ctx }) {
  const t = useTokens();
  const id = `param-${f.path.join('-')}`;
  if (f.children)
    return (
      <Box component="fieldset" sx={{ border: 'none', m: 0, p: 0, pl: { sm: 1.5 }, borderLeft: { sm: `2px solid ${t.rule}` }, my: 1, minWidth: 0 }}>
        <Box component="legend" sx={{ fontSize: t.type.body, fontWeight: 600, p: 0, float: 'left', width: '100%' }}>
          {f.label}
        </Box>
        <Box sx={{ clear: 'both' }}>
          {f.help && <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '75ch' }}>{f.help}</Box>}
          <FieldList fields={f.children} ctx={ctx} />
        </Box>
      </Box>
    );
  const problem = problemAt(ctx.problems, f.path);
  const empty = problem === EMPTY;
  return (
    <Field
      id={id}
      label={`${f.label}${f.required && f.fallback === undefined ? ' (required)' : ''}`}
      field={`${ctx.fieldPrefix}.${f.path.join('.')}`}
      help={f.help}
      problem={empty ? null : problem}
    >
      <Control f={f} id={id} value={getAt(ctx.values, f.path)} set={v => ctx.set(f.path, v)} ctx={ctx} />
    </Field>
  );
}

/** The default in words, as the empty choice of a field. */
const defaultWords = (f: FormField): string => {
  if (f.fallback === undefined || f.fallback === '') return f.required ? 'Choose one' : 'Not set';
  return `${f.options?.find(o => o.value === f.fallback)?.label ?? valueWords(f.fallback)} (default)`;
};
const hint = (f: FormField) => f.placeholder ?? (f.fallback === undefined || f.fallback === '' ? undefined : String(f.fallback));
const asText = (v: unknown) => (v === undefined || v === null ? undefined : String(v));

function Control({ f, id, value, set, ctx }: { f: FormField; id: string; value: unknown; set: (v: unknown) => void; ctx: Ctx }) {
  const t = useTokens();
  switch (f.widget) {
    case 'boolean':
      return (
        <Pick
          id={id}
          label={f.label}
          value={value === true ? 'yes' : value === false ? 'no' : undefined}
          empty={defaultWords(f)}
          onChange={v => set(v === 'yes' ? true : v === 'no' ? false : undefined)}
          options={[
            { value: 'yes', label: 'Yes' },
            { value: 'no', label: 'No' },
          ]}
        />
      );
    case 'enum': {
      // The empty text is a value of some schemas ("": the default): it is the empty choice here.
      const options = (f.options ?? []).filter(o => o.value !== '');
      return <Pick id={id} label={f.label} value={asText(value) || undefined} empty={defaultWords(f)} onChange={v => set(options.find(o => String(o.value) === v)?.value)} options={options.map(o => ({ value: String(o.value), label: o.label }))} />;
    }
    case 'number':
      return (
        <Box sx={{ display: 'flex', alignItems: 'center', gap: 1 }}>
          <TextField
            id={id}
            size="small"
            type="number"
            value={asText(value) ?? ''}
            placeholder={hint(f)}
            onChange={e => {
              const n = Number(e.target.value);
              set(e.target.value === '' || !isFinite(n) ? undefined : n);
            }}
            inputProps={{ min: f.schema.minimum, max: f.schema.maximum, step: f.schema.type === 'integer' ? 1 : 'any' }}
            sx={{ width: 140 }}
          />
          {f.unit && <Box sx={{ fontSize: t.type.small, color: t.muted }}>{f.unit}</Box>}
        </Box>
      );
    case 'quantity': {
      const base = quantity(f.fallback) ?? 0;
      const presets = base >= 2 ** 30 ? [1, 2, 4].map(k => `${Math.round((base / 2 ** 30) * k)}Gi`) : [];
      return <Amount id={id} label={f.label} value={asText(value)} onChange={set} placeholder={hint(f)} presets={presets} />;
    }
    case 'storageClass':
      return <StorageClassPick id={id} label={f.label} value={asText(value)} onChange={set} />;
    case 'network':
      return <NetworkPick id={id} label={f.label} value={asText(value)} onChange={set} host={ctx.host} />;
    case 'runtimeClass':
      return <RuntimeClassPick id={id} label={f.label} value={asText(value)} onChange={set} host={ctx.host} />;
    case 'intOrString':
      return <TextInput id={id} value={asText(value)} onChange={v => set(asIntOrString(v))} placeholder={hint(f)} mono width={180} />;
    case 'text':
      return <TextField id={id} multiline minRows={3} fullWidth size="small" value={asText(value) ?? ''} placeholder={hint(f)} onChange={e => set(e.target.value || undefined)} inputProps={{ spellCheck: false, style: { fontFamily: t.font.mono, fontSize: t.type.small } }} sx={{ maxWidth: 640 }} />;
    case 'stringList':
      return <ListInput id={id} value={value as string[] | undefined} onChange={set} options={(f.schema.items?.enum ?? []).map(String)} placeholder="Type one and press Enter" />;
    case 'objectList':
      return <ObjectList f={f} value={(value as Values[] | undefined) ?? []} set={set} ctx={ctx} />;
    case 'map':
      return <KeyValueInput id={id} value={value as Record<string, string> | undefined} onChange={set} keyLabel="Name" />;
    case 'hostSelector':
      return <HostSelector id={id} value={value as Record<string, string> | undefined} onChange={set} ctx={ctx} />;
    case 'yaml':
      return <YamlInput id={id} label={f.label} value={value} onChange={set} rows={4} />;
    default:
      return <TextInput id={id} value={asText(value)} onChange={set} placeholder={hint(f)} mono width={f.widget === 'image' ? 560 : 360} />;
  }
}

/** A list of objects: each entry is a small form of its own. */
function ObjectList({ f, value, set, ctx }: { f: FormField; value: Values[]; set: (v: unknown) => void; ctx: Ctx }) {
  const t = useTokens();
  const put = (next: Values[]) => set(next.length ? next : undefined);
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1 }}>
      {value.map((entry, i) => (
        <Box key={i} role="group" aria-label={`${f.label} ${i + 1}`} sx={{ border: `1px solid ${t.rule}`, borderRadius: `${t.radius.panel}px`, px: 1.5, py: 0.5 }}>
          <Box sx={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <Box sx={{ fontSize: t.type.small, color: t.muted }}>
              {f.label} {i + 1}
            </Box>
            <Action variant="text" icon="mdi:close" onClick={() => put(value.filter((_, j) => j !== i))}>
              Remove
            </Action>
          </Box>
          <SchemaForm schema={f.schema.items} values={entry} onChange={v => put(value.map((x, j) => (j === i ? v ?? {} : x)))} cluster={ctx.cluster} host={ctx.host} fieldPrefix={`${ctx.fieldPrefix}.${f.path.join('.')}[${i}]`} />
        </Box>
      ))}
      <Box>
        <Action icon="mdi:plus" onClick={() => put([...value, {}])}>
          Add
        </Action>
      </Box>
    </Box>
  );
}

const DEFAULT_CLASS = 'storageclass.kubernetes.io/is-default-class';

/** A storage class of this cluster; the empty choice says which one the default is. */
export function StorageClassPick({ id, label, value, onChange, fallback }: { id?: string; label: string; value: string | undefined; onChange: (v: string | undefined) => void; fallback?: string }) {
  const v = useCloister();
  const classes = v.storageClasses.items;
  const def = fallback || classes.find(c => c.metadata.annotations?.[DEFAULT_CLASS] === 'true')?.metadata.name;
  // Without the right to list them the name can still be typed.
  if (v.storageClasses.error) return <TextInput id={id} value={value} onChange={onChange} placeholder="Default" mono />;
  return (
    <Pick
      id={id}
      label={label}
      value={value}
      onChange={onChange}
      empty={def ? `Default (${def})` : v.storageClasses.loaded ? 'Default (this cluster has none: choose one)' : 'Default'}
      options={[...classes].sort((a, b) => a.metadata.name.localeCompare(b.metadata.name)).map(c => ({ value: c.metadata.name, label: `${c.metadata.name} (${(c as any).provisioner ?? 'unknown'})` }))}
    />
  );
}

interface NamePickProps {
  id: string;
  label: string;
  value: string | undefined;
  onChange: (v: string | undefined) => void;
  host?: HostedCluster | null;
}

/** One of the names a hosted cluster allows; what it does not allow is not offered, and the form says who can allow more. */
function AllowedPick({ id, label, value, onChange, allowed, found, empty, none }: NamePickProps & { allowed: string[]; found: Names; empty: string; none: string }) {
  const t = useTokens();
  const gone = (n: string) => (found.state === 'some' || found.state === 'none') && !found.names.includes(n);
  return (
    <>
      <Pick id={id} label={label} value={value} onChange={onChange} empty={empty} options={allowed.map(n => ({ value: n, label: gone(n) ? `${n} (not found in this cluster)` : n }))} />
      {!allowed.length && (
        <Box sx={{ fontSize: t.type.small, color: t.muted, mt: 0.5, maxWidth: '75ch' }}>
          {none} {WHO_ALLOWS}
        </Box>
      )}
    </>
  );
}

/** The network of a node VM: the pod network, or one its cluster allows. Without a cluster (a provider's page) every network Multus offers. */
function NetworkPick({ host, ...p }: NamePickProps) {
  const nets = useNetworks();
  // A pool may name a network of its nodes namespace without the namespace: show it as the full name it means.
  const value = host && p.value ? fullNetwork(host.metadata.name, p.value) : p.value;
  if (host) return <AllowedPick {...p} value={value} allowed={allowedNetworks(host)} found={nets} empty="The pod network" none="This cluster allows no other network." />;
  if (nets.state === 'denied') return <TextInput id={p.id} value={p.value} onChange={p.onChange} placeholder="The pod network, or <namespace>/<name>" mono />;
  return <Pick {...p} empty={nets.state === 'none' ? 'The pod network (this cluster offers no other)' : 'The pod network'} options={nets.names.map(n => ({ value: n, label: n }))} />;
}

/** The runtime class of a node pod: this cluster's default, or one its cluster allows. */
function RuntimeClassPick({ host, ...p }: NamePickProps) {
  const classes = useRuntimeClasses();
  if (host) return <AllowedPick {...p} allowed={allowedRuntimeClasses(host)} found={classes} empty="The default runtime" none="This cluster allows no other runtime class." />;
  if (classes.state === 'denied') return <TextInput id={p.id} value={p.value} onChange={p.onChange} placeholder="The default runtime" mono />;
  return <Pick {...p} empty={classes.state === 'none' ? 'The default runtime (this cluster has no other)' : 'The default runtime'} options={classes.names.map(n => ({ value: n, label: n }))} />;
}

/** Labels a host must have, with the labels that exist to choose from, and how many hosts match now. */
function HostSelector({ id, value, onChange, ctx }: { id: string; value: Record<string, string> | undefined; onChange: (v: Record<string, string> | undefined) => void; ctx: Ctx }) {
  const t = useTokens();
  const v = useCloister();
  const seen = [...new Set(v.hosts.items.flatMap(h => Object.entries(ownLabels(h)).map(([k, x]) => `${k}=${x}`)))].sort();
  const match = hostsFor(v.hosts.items, ctx.cluster, { ...ctx.values, hostSelector: value });
  return (
    <Box id={id}>
      {seen.length > 0 && (
        <Autocomplete
          size="small"
          options={seen.filter(s => value?.[s.split('=')[0]] !== s.slice(s.indexOf('=') + 1))}
          value={null}
          blurOnSelect
          onChange={(_e, s) => s && onChange({ ...value, [s.split('=')[0]]: s.slice(s.indexOf('=') + 1) })}
          renderInput={p => <TextField {...p} placeholder="Choose a label of your hosts" inputProps={{ ...p.inputProps, 'aria-label': 'Choose a label of your hosts' }} />}
          sx={{ maxWidth: 640, mb: 1 }}
        />
      )}
      <KeyValueInput value={value} onChange={onChange} keyLabel="Label" />
      {v.hosts.loaded && !v.hosts.error && (
        <Box sx={{ mt: 1, display: 'flex', gap: 1, flexWrap: 'wrap', alignItems: 'center' }} role="status">
          <StateLabel tone={match.free.length ? 'ok' : 'warn'}>
            {match.free.length ? `${count(match.free.length, 'free host')} ${match.free.length === 1 ? 'matches' : 'match'}: ${match.free.slice(0, 4).map(h => h.metadata.name).join(', ')}${match.free.length > 4 ? ' and more' : ''}` : 'No free host matches now'}
          </StateLabel>
          {match.almost.length > 0 && (
            <Box component="span" sx={{ fontSize: t.type.small, color: t.muted }}>
              {match.almost.slice(0, 3).map(a => `${a.host.metadata.name}: ${a.reason}`).join('. ')}
            </Box>
          )}
          <RLink to={hrefFor('hosts')}>See hosts</RLink>
        </Box>
      )}
    </Box>
  );
}
