/*
 * Whether the nodes reach the local network around this cluster. Cloister
 * closes this cluster's own addresses by itself; the rest of the LAN is a
 * choice, made knowing what each answer costs.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { lanClosed, PRIVATE_RANGES, withLan } from '../../model/clusterSpec';
import { without } from '../../model/clusterSpecPresets';
import { listWords } from '../../model/format';
import { HostedClusterSpec } from '../../model/types';
import { Field, ListInput } from '../../ui/form';
import { Check } from '../pools/controls';

/** With `exceptions` the single addresses to keep open can be typed here too. */
export function LanReach({ value, onChange, exceptions, problem }: { value: HostedClusterSpec; onChange: (v: HostedClusterSpec) => void; exceptions?: boolean; problem?: string | null }) {
  const closed = lanClosed(value);
  return (
    <Box>
      <Check
        label="Close your local network to its nodes"
        help={
          closed
            ? `Closed: ${listWords(PRIVATE_RANGES)}. What is on your network does not work from inside: a NAS for volumes, a private registry, a proxy, a DNS server of yours. Open single addresses again as exceptions.`
            : 'Now the nodes reach the internet and also the other machines of your network: storage, routers, other servers. Only the addresses of this cluster are closed.'
        }
        checked={closed}
        onChange={x => onChange(withLan(value, x))}
      />
      {exceptions && closed && (
        <Field id="lan-allowed" label="Exceptions" field="spec.isolation.allowedCIDRs" problem={problem} help="What they may still reach there, such as your registry.">
          <ListInput
            id="lan-allowed"
            value={value.isolation?.allowedCIDRs}
            onChange={x => onChange({ ...value, isolation: { ...without(value.isolation, 'allowedCIDRs'), ...(x?.length ? { allowedCIDRs: x } : {}) } })}
            placeholder="192.168.1.10/32, then Enter"
          />
        </Field>
      )}
    </Box>
  );
}
