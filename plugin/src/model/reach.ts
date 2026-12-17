/*
 * Who can reach whom around a hosted cluster, in words, from its settings
 * and what enforces them here (the policies themselves are made by the
 * operator, internal/core/cluster_policies.go). The drawing and the list of
 * the Networking tab say the same facts.
 */

import { listWords } from './format';
import { networkWall } from './isolation';
import { condition, HostedCluster, PlatformStatus } from './types';

export type Place = 'people' | 'api' | 'etcd' | 'nodes' | 'internet' | 'lan' | 'host' | 'others';

export const PLACE_WORDS: Record<Place, string> = {
  people: 'People and tools',
  api: 'Its API server',
  etcd: 'Its etcd',
  nodes: 'Its nodes',
  internet: 'The internet',
  lan: 'Your local network',
  host: 'This cluster',
  others: 'Other hosted clusters',
};

export interface Path {
  from: Place;
  to: Place;
  /** open: as planned; closed: the wall holds; gap: open and it should be looked at. */
  state: 'open' | 'closed' | 'gap';
  text: string;
}

const HOW = { NodePort: "a port of this cluster's nodes", LoadBalancer: 'an address of its own', Passthrough: "this cluster's web entrance (Traefik), without opening the encryption" } as const;

export const howReached = (c: HostedCluster) => HOW[c.spec.endpoint?.type ?? 'NodePort'];

export function paths(c: HostedCluster, platform: PlatformStatus | undefined): Path[] {
  const wall = networkWall(c, platform);
  const closed = wall !== false;
  const allowed = c.spec.endpoint?.allowedCIDRs ?? [];
  const blocked = c.spec.isolation?.blockedCIDRs ?? [];
  const exceptions = c.spec.isolation?.allowedCIDRs ?? [];
  const answers = condition(c, 'EndpointReady')?.status !== 'False';
  const why = c.spec.isolation?.networkPolicies === false ? 'Network policies are turned off for this cluster.' : "Nothing on this cluster enforces the policies Cloister wrote.";
  return [
    {
      from: 'people',
      to: 'api',
      state: 'open',
      text: `Through ${howReached(c)}${c.status?.endpoint ? `, at ${c.status.endpoint}` : ''}. ${allowed.length ? `Only from ${listWords(allowed)}.` : 'From any address; it asks everybody for a key.'}${answers ? '' : ' It does not answer now.'}`,
    },
    { from: 'nodes', to: 'api', state: 'open', text: 'The nodes ask their API server what to run. It reaches back to them through a tunnel the nodes open, so no door is needed on their side.' },
    { from: 'api', to: 'etcd', state: 'open', text: 'With a certificate. Nothing else of this cluster or of the nodes gets there.' },
    { from: 'nodes', to: 'etcd', state: closed ? 'closed' : 'gap', text: closed ? 'Closed. The nodes never see the database, and it asks for a certificate they do not have.' : `${why} The database still asks for a certificate the nodes do not have.` },
    { from: 'nodes', to: 'internet', state: 'open', text: 'To get images and for whatever runs there.' },
    { from: 'nodes', to: 'host', state: closed ? 'closed' : 'gap', text: closed ? 'Its pods, Services, nodes and API are closed. Only DNS is open.' : `${why} The nodes reach the pods, Services and machines of this cluster.` },
    { from: 'nodes', to: 'others', state: closed ? 'closed' : 'gap', text: closed ? 'Closed, as the rest of this cluster. Their published API servers ask for a key.' : `${why} The nodes reach those of other hosted clusters.` },
    {
      from: 'nodes',
      to: 'lan',
      state: !closed ? 'gap' : blocked.length ? 'closed' : 'gap',
      text: !closed
        ? `${why} Blocked networks are not blocked.`
        : blocked.length
        ? `Closed for ${listWords(blocked)}${exceptions.length ? `, but open for ${listWords(exceptions)}` : ''}.`
        : "Open: only this cluster's own addresses are closed. Block your networks in its isolation settings if the people inside should not reach them.",
    },
    { from: 'host', to: 'nodes', state: closed ? 'closed' : 'gap', text: closed ? 'Other pods of this cluster cannot start a connection to the nodes.' : `${why} Pods of this cluster reach the nodes.` },
  ];
}
