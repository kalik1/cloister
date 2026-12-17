/*
 * Whether the nodes reach the local network around this cluster. Cloister
 * closes this cluster's own addresses by itself; the rest of the LAN is a
 * choice, made knowing what each answer costs. Only nodes that run here
 * are bound by it: where that is not so, it says who decides instead.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { lanClosed, outsideWords, PRIVATE_RANGES, withLan } from '../../model/clusterSpec';
import { without } from '../../model/clusterSpecPresets';
import { listWords } from '../../model/format';
import { outsidePools } from '../../model/isolation';
import { HostedClusterSpec, NodePool } from '../../model/types';
import { Field, ListInput } from '../../ui/form';
import { Notice } from '../../ui/kit';
import { Check } from '../pools/controls';

interface LanReachProps {
  value: HostedClusterSpec;
  pools: NodePool[];
  onChange: (v: HostedClusterSpec) => void;
  /** The single addresses to keep open can be typed here too. */
  exceptions?: boolean;
  problem?: string | null;
}

export function LanReach({ value, pools, onChange, exceptions, problem }: LanReachProps) {
  const v = useCloister();
  const closed = lanClosed(value);
  const outside = outsidePools(pools, v.providers.items);
  const notes = Object.values(outsideWords(pools, v.providers.items)).filter(Boolean);
  const platform = v.config?.status?.platform;
  return (
    <Box>
      {!outside.all && (
        <Check
          label={outside.pools.length ? 'Close your local network to the nodes that run here' : 'Close your local network to its nodes'}
          help={
            closed
              ? `Closed: ${listWords(PRIVATE_RANGES)}. What is on your network does not work from inside: a NAS for volumes, a private registry, a proxy, a DNS server of yours. Open single addresses again as exceptions.`
              : 'Now the nodes reach the internet and also the other machines of your network: storage, routers, other servers. Only the addresses of this cluster are closed.'
          }
          checked={closed}
          onChange={x => onChange(withLan(value, x))}
        />
      )}
      {!outside.all && platform && !platform.networkPolicyEngine && (
        <Notice tone="err" title="Nothing here enforces it" sx={{ mt: 1 }}>
          The network plugin of this cluster ignores network policies: the nodes reach your network and this cluster, whatever you choose. Calico and Cilium enforce them.
        </Notice>
      )}
      {notes.map(x => (
        <Notice key={x} sx={{ mt: 1 }}>
          {x}
        </Notice>
      ))}
      {exceptions && closed && !outside.all && (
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
