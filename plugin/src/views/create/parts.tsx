/* Editors of the repeated parts of a HostedCluster: people, tolerations, resources of a component. */

import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import React from 'react';
import { ComponentSpec, ResourceRequirements, Subject, Toleration } from '../../model/types';
import { Field, ListInput } from '../../ui/form';
import { Action, IconAction } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import { Pick } from '../pools/controls';

const KINDS = [
  { value: 'Group', label: 'Group' },
  { value: 'User', label: 'User' },
  { value: 'ServiceAccount', label: 'Service account' },
];
const RBAC = 'rbac.authorization.k8s.io';

function Text({ label, value, onChange, width }: { label: string; value: string | undefined; onChange: (v: string) => void; width?: string }) {
  return <TextField size="small" value={value ?? ''} placeholder={label} onChange={e => onChange(e.target.value.trim())} inputProps={{ 'aria-label': label, spellCheck: false }} sx={{ flex: width ?? '1 1 160px', minWidth: 0 }} />;
}

function Rows<T>({ value, onChange, add, blank, what, row }: { value: T[]; onChange: (v: T[] | undefined) => void; add: string; blank: T; what: string; row: (x: T, edit: (p: Partial<T>) => void) => React.ReactNode }) {
  const put = (next: T[]) => onChange(next.length ? next : undefined);
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1, maxWidth: 760 }}>
      {value.map((x, i) => (
        <Box key={i} role="group" aria-label={`${what} ${i + 1}`} sx={{ display: 'flex', gap: 1, alignItems: 'center', flexWrap: { xs: 'wrap', sm: 'nowrap' } }}>
          {row(x, p => put(value.map((y, j) => (j === i ? { ...y, ...p } : y))))}
          <IconAction icon="mdi:close" label={`Remove ${what.toLowerCase()} ${i + 1}`} onClick={() => put(value.filter((_, j) => j !== i))} />
        </Box>
      ))}
      <Box>
        <Action icon="mdi:plus" onClick={() => put([...value, blank])}>
          {add}
        </Action>
      </Box>
    </Box>
  );
}

export function Subjects({ value, onChange }: { value: Subject[] | undefined; onChange: (v: Subject[] | undefined) => void }) {
  return (
    <Rows<Subject>
      value={value ?? []}
      onChange={onChange}
      add="Add a person or group"
      what="Person"
      blank={{ kind: 'Group', name: '', apiGroup: RBAC }}
      row={(x, edit) => (
        <>
          <Box sx={{ flex: '0 0 160px' }}>
            <Pick label="Kind" value={x.kind} options={KINDS} onChange={k => edit(k === 'ServiceAccount' ? { kind: k, apiGroup: undefined } : { kind: (k ?? 'Group') as Subject['kind'], apiGroup: RBAC, namespace: undefined })} />
          </Box>
          <Text label="Name" value={x.name} onChange={name => edit({ name })} />
          {x.kind === 'ServiceAccount' && <Text label="Namespace" value={x.namespace} onChange={namespace => edit({ namespace })} />}
        </>
      )}
    />
  );
}

export function Tolerations({ value, onChange }: { value: Toleration[] | undefined; onChange: (v: Toleration[] | undefined) => void }) {
  return (
    <Rows<Toleration>
      value={value ?? []}
      onChange={onChange}
      add="Add a toleration"
      what="Toleration"
      blank={{ key: '', operator: 'Exists' }}
      row={(x, edit) => (
        <>
          <Text label="Key" value={x.key} onChange={key => edit({ key })} />
          <Text label="Value (empty: any)" value={x.value} onChange={v => edit(v ? { value: v, operator: 'Equal' } : { value: undefined, operator: 'Exists' })} />
          <Box sx={{ flex: '0 0 190px' }}>
            <Pick label="Effect" value={x.effect} empty="Every effect" options={['NoSchedule', 'PreferNoSchedule', 'NoExecute'].map(e => ({ value: e, label: e }))} onChange={effect => edit({ effect })} />
          </Box>
        </>
      )}
    />
  );
}

/** CPU and memory asked for and allowed; empty keeps Cloister's numbers. */
export function Resources({ value, onChange, id }: { value: ResourceRequirements | undefined; onChange: (v: ResourceRequirements | undefined) => void; id: string }) {
  const t = useTokens();
  const set = (kind: 'requests' | 'limits', k: string, x: string) => {
    const part = { ...value?.[kind], [k]: x };
    if (!x) delete part[k];
    const next = { ...value, [kind]: part };
    if (!Object.keys(part).length) delete next[kind];
    onChange(Object.keys(next).length ? next : undefined);
  };
  return (
    <Box id={id} sx={{ display: 'grid', gridTemplateColumns: 'auto 110px 110px', gap: 1, alignItems: 'center', justifyContent: 'start', fontSize: t.type.small }}>
      <span />
      <Box sx={{ color: t.muted }}>CPU</Box>
      <Box sx={{ color: t.muted }}>Memory</Box>
      {(['requests', 'limits'] as const).map(kind => (
        <React.Fragment key={kind}>
          <Box>{kind === 'requests' ? 'Asks for' : 'At most'}</Box>
          {(['cpu', 'memory'] as const).map(k => (
            <TextField key={k} size="small" value={value?.[kind]?.[k] ?? ''} placeholder={k === 'cpu' ? '500m' : '1Gi'} onChange={e => set(kind, k, e.target.value.trim())} inputProps={{ 'aria-label': `${kind === 'requests' ? 'Asks for' : 'At most'}, ${k === 'cpu' ? 'CPU' : 'memory'}`, spellCheck: false }} />
          ))}
        </React.Fragment>
      ))}
    </Box>
  );
}

/** Resources and flags of one control plane component. */
export function Component({ title, path, value, onChange, bad, flags = true }: { title: string; path: string; value: ComponentSpec | undefined; onChange: (v: ComponentSpec | undefined) => void; bad: (f: string) => string | null; flags?: boolean }) {
  const set = (k: keyof ComponentSpec, x: unknown) => {
    const next = { ...value, [k]: x };
    if (x === undefined) delete next[k];
    onChange(Object.keys(next).length ? (next as ComponentSpec) : undefined);
  };
  return (
    <>
      <Field id={`${path}-resources`} label={`${title}: resources`} field={`spec.${path}.resources`} problem={bad(`${path}.resources`)}>
        <Resources id={`${path}-resources`} value={value?.resources} onChange={x => set('resources', x)} />
      </Field>
      {flags && (
        <Field id={`${path}-args`} label={`${title}: more flags`} field={`spec.${path}.extraArgs`} problem={bad(`${path}.extraArgs`)}>
          <ListInput id={`${path}-args`} value={value?.extraArgs} onChange={x => set('extraArgs', x)} placeholder="--name=value, then Enter" />
        </Field>
      )}
    </>
  );
}
