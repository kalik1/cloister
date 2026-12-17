/* A static address, for a host and for the live system of a boot media. */

import TextField from '@mui/material/TextField';
import React from 'react';
import { FieldProblem, problemOf } from '../../model/poolSpec';
import { HostNetwork } from '../../model/types';
import { Field, ListInput, TextInput } from '../../ui/form';
import { Check } from '../pools/controls';

export function NetworkFields({ value, onChange, problems, help }: { value: HostNetwork | undefined; onChange: (n: HostNetwork | undefined) => void; problems: FieldProblem[]; help: string }) {
  const bad = (f: string) => problemOf(problems, `network.${f}`);
  const set = (k: Exclude<keyof HostNetwork, 'address'>, x: unknown) => {
    const next: HostNetwork = { ...value, address: value?.address ?? '', [k]: x };
    if (x === undefined) delete next[k];
    onChange(next);
  };
  return (
    <>
      <Check label="Give it a fixed address" help={help} checked={!!value} onChange={x => onChange(x ? { address: '' } : undefined)} />
      {value && (
        <>
          <Field id="net-address" label="Address" field="spec.network.address" problem={bad('address')}>
            <TextInput id="net-address" value={value.address} onChange={x => onChange({ ...value, address: x ?? '' })} placeholder="192.0.2.10/24" mono width={220} />
          </Field>
          <Field id="net-gateway" label="Gateway" field="spec.network.gateway" problem={bad('gateway')}>
            <TextInput id="net-gateway" value={value.gateway} onChange={x => set('gateway', x)} placeholder="192.0.2.1" mono width={220} />
          </Field>
          <Field id="net-dns" label="DNS servers" field="spec.network.dns" problem={bad('dns')}>
            <ListInput id="net-dns" value={value.dns} onChange={x => set('dns', x)} placeholder="192.0.2.53, then Enter" />
          </Field>
          <Field id="net-interface" label="Network card" field="spec.network.interface" help="Its name or MAC address. Empty: the one that reached Cloister.">
            <TextInput id="net-interface" value={value.interface} onChange={x => set('interface', x)} placeholder="52:54:00:12:34:56" mono width={220} />
          </Field>
          <Field id="net-vlan" label="VLAN" field="spec.network.vlan" problem={bad('vlan')}>
            <TextField id="net-vlan" size="small" type="number" value={value.vlan || ''} placeholder="None" onChange={e => set('vlan', e.target.value === '' ? undefined : parseInt(e.target.value, 10))} sx={{ width: 120 }} />
          </Field>
        </>
      )}
    </>
  );
}
