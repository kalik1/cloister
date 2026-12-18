/* Networking: who can reach whom, drawn and in words; how the API server is reached; the networks inside. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { networkWall, outsidePools } from '../../model/isolation';
import { namespacesOf, titleOf } from '../../model/names';
import { Path, paths, PLACE_WORDS } from '../../model/reach';
import { condition } from '../../model/types';
import { clusterHref, k4allAddonUrl } from '../../shell/nav';
import { CopyButton } from '../../ui/Copy';
import { Band, Columns, KV, LinkAction, Mono, Notice, Panel, Stack } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import type { TabProps } from '.';
import { editReason } from './actions';
import { ReachDrawing } from './ReachDrawing';

const STATE_WORD: Record<Path['state'], ['ok' | 'idle' | 'warn', string]> = { open: ['ok', 'Open'], closed: ['idle', 'Closed'], gap: ['warn', 'Open, look at it'] };
const TYPE_WORDS = { NodePort: "A port on this cluster's nodes (NodePort)", LoadBalancer: 'An address of its own (LoadBalancer)', Passthrough: "A name behind this cluster's Traefik (TLS passthrough)" } as const;

export function NetworkingTab({ c, pools }: TabProps) {
  const t = useTokens();
  const v = useCloister();
  const name = c.metadata.name;
  const platform = v.config?.status?.platform;
  const rights = useClusterRights(name);
  const outside = outsidePools(pools, v.providers.items);
  const list = paths(c, platform, outside);
  const lanOpen = !outside.all && c.spec.isolation?.networkPolicies !== false && !c.spec.isolation?.blockedCIDRs?.length;
  const e = c.spec.endpoint ?? {};
  const type = e.type ?? 'NodePort';
  const net = c.spec.networking ?? {};
  const ep = condition(c, 'EndpointReady');
  const ns = namespacesOf(c);
  const change = (
    <LinkAction to={clusterHref(name, 'edit')} reason={editReason(c, rights)}>
      Change it
    </LinkAction>
  );
  const k4allPage = v.capabilities.k4all ? k4allAddonUrl('networking') : null;
  return (
    <>
      {ep?.status === 'False' && (
        <Notice tone="warn" title="Its API server does not answer at its address">
          {ep.message}
        </Notice>
      )}
      {lanOpen && (
        <Notice tone="warn" title="Your local network is open to its nodes" action={<LinkAction to={clusterHref(name, 'edit')} reason={editReason(c, rights)}>Block networks</LinkAction>}>
          Cloister closes the addresses of this cluster, not the rest of your network: whoever runs something on the nodes can reach your storage, routers and other machines. Block those networks if they should not.
        </Notice>
      )}
      <Band label="Who can reach whom">
        <Box component="h2" sx={{ m: 0, mb: 1, fontSize: t.type.section, fontWeight: 600 }}>
          Who can reach whom
        </Box>
        <ReachDrawing list={list} name={titleOf(c)} breached={networkWall(c, platform) === false} />
        <Box sx={{ display: 'flex', gap: 2.5, flexWrap: 'wrap', mt: 1, fontSize: t.type.small, color: t.bandMuted }}>
          <span>A line with a head: open.</span>
          <span>A line with a bar: the wall stops it.</span>
          <span>Amber: open, and worth a look.</span>
        </Box>
      </Band>
      <Panel title="The same in words" dense actions={change}>
        <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0 }}>
          {list.map((p, i) => {
            const [tone, word] = STATE_WORD[p.state];
            return (
              <Box component="li" key={`${p.from}/${p.to}`} sx={{ display: 'grid', alignItems: 'start', gridTemplateColumns: { xs: 'minmax(0, 1fr)', md: '280px 150px minmax(0, 1fr)' }, gap: { xs: 0.25, md: 1.5 }, px: 2, py: 1, borderTop: i ? `1px solid ${t.rule}` : 'none', fontSize: t.type.body }}>
                <Box sx={{ fontWeight: 600 }}>
                  {PLACE_WORDS[p.from]} to {PLACE_WORDS[p.to].charAt(0).toLowerCase() + PLACE_WORDS[p.to].slice(1)}
                </Box>
                <StateLabel tone={tone}>{word}</StateLabel>
                <Box sx={{ color: t.muted, fontSize: t.type.small, overflowWrap: 'anywhere', maxWidth: '75ch' }}>{p.text}</Box>
              </Box>
            );
          })}
        </Box>
      </Panel>
      <Columns min={380}>
        <Stack>
          <Panel title="Its address">
            <KV
              labelWidth={150}
              rows={[
                ['Address', c.status?.endpoint ? <Box component="span" sx={{ display: 'inline-flex', alignItems: 'center' }}><Mono>{c.status.endpoint}</Mono><CopyButton text={c.status.endpoint} what="the address" /></Box> : 'Not known yet'],
                ['Reached through', TYPE_WORDS[type]],
                e.hostname ? ['Name', <Mono>{e.hostname}</Mono>] : null,
                ['Who may connect', e.allowedCIDRs?.length ? e.allowedCIDRs.join(', ') : 'Any address. It asks everybody for a key.'],
                e.loadBalancerClass ? ['Load balancer class', <Mono>{e.loadBalancerClass}</Mono>] : type === 'LoadBalancer' && platform?.loadBalancer ? ['Address given by', platform.loadBalancer] : null,
              ]}
            />
          </Panel>
          <Panel title="Enforced here by" actions={k4allPage ? <LinkAction to={k4allPage}>Networking in k4all</LinkAction> : undefined}>
            <KV
              labelWidth={150}
              rows={[
                ['Policies', platform?.networkPolicyEngine ? `${platform.networkPolicyEngine}, from this cluster` : platform ? 'Nothing: the pod network here does not enforce policies' : 'Not known'],
                ['Written in', <><Mono>{ns.cp}</Mono> and <Mono>{ns.nodes}</Mono></>],
                ['Closed as "this cluster"', platform?.managementCIDRs?.length ? platform.managementCIDRs.join(', ') : 'Not reported yet'],
                ['Closed on request', c.spec.isolation?.blockedCIDRs?.length ? c.spec.isolation.blockedCIDRs.join(', ') : 'Nothing more'],
                ['Open all the same', c.spec.isolation?.allowedCIDRs?.length ? c.spec.isolation.allowedCIDRs.join(', ') : 'Nothing'],
              ]}
            />
          </Panel>
        </Stack>
        <Panel title="Inside">
          <KV
            labelWidth={150}
            rows={[
              ['Pods get', <Mono>{net.podCIDR ?? '10.244.0.0/16'}</Mono>],
              ['Services get', <Mono>{net.serviceCIDR ?? '10.112.0.0/16'}</Mono>],
              ['DNS name', <Mono>{net.dnsDomain ?? 'cluster.local'}</Mono>],
              ['Pod network', net.cni === 'None' ? 'None from Cloister: install your own' : net.cni ?? 'Calico'],
              ['LoadBalancer inside', c.spec.addons?.loadBalancer ? 'Yes, Cloister gives Services an address' : 'No, unless you install one'],
            ]}
          />
        </Panel>
      </Columns>
    </>
  );
}
