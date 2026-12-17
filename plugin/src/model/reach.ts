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

/** Nodes the policies of this cluster do not bind: machines of their own, on the network around it or in another place. */
export interface Outside {
  /** Their pools. */
  pools: string[];
  /** No node is a pod or a virtual machine here. */
  all: boolean;
}

const NONE: Outside = { pools: [], all: false };

/**
 * Every way there is. `networkPolicies: false` opens only the nodes' way
 * out: the control plane and the way in stay closed. Without an engine
 * that enforces policies nothing is closed at all.
 */
export function paths(c: HostedCluster, platform: PlatformStatus | undefined, outside: Outside = NONE): Path[] {
  const off = c.spec.isolation?.networkPolicies === false;
  const enforced = !platform || (!!platform.networkPolicyEngine && (off || networkWall(c, platform) !== false));
  const why = platform && !platform.networkPolicyEngine ? 'Nothing on this cluster enforces the policies Cloister wrote.' : 'The network policies are not in place yet.';
  const allowed = c.spec.endpoint?.allowedCIDRs ?? [];
  const blocked = c.spec.isolation?.blockedCIDRs ?? [];
  const exceptions = c.spec.isolation?.allowedCIDRs ?? [];
  const answers = condition(c, 'EndpointReady')?.status !== 'False';

  // What holds for nodes that run here, then what is different for the others.
  const others = outside.pools.length ? `The nodes of ${listWords(outside.pools)} are machines on your own network: only its firewalls limit them.` : '';
  const way = (from: Place, to: Place, shut: boolean, closedText: string, openText: string, freeText = others): Path => ({
    from,
    to,
    state: shut && !(freeText && outside.pools.length) ? 'closed' : 'gap',
    text: [outside.all && freeText ? '' : shut ? closedText : openText, outside.pools.length ? freeText : ''].filter(Boolean).join(' '),
  });

  return [
    {
      from: 'people',
      to: 'api',
      state: 'open',
      text: `Through ${howReached(c)}${c.status?.endpoint ? `, at ${c.status.endpoint}` : ''}. ${allowed.length ? `Only from ${listWords(allowed)}.` : 'From any address; it asks everybody for a key.'}${answers ? '' : ' It does not answer now.'}`,
    },
    { from: 'nodes', to: 'api', state: 'open', text: 'The nodes ask their API server what to run. It reaches back to them through a tunnel the nodes open, so no door is needed on their side.' },
    { from: 'api', to: 'etcd', state: 'open', text: 'With a certificate. Nothing else of this cluster or of the nodes gets there.' },
    way('nodes', 'etcd', enforced, 'Closed. The nodes never see the database, and it asks for a certificate they do not have.', `${why} The database still asks for a certificate the nodes do not have.`, ''),
    { from: 'nodes', to: 'internet', state: 'open', text: 'To get images and for whatever runs there.' },
    way(
      'nodes',
      'host',
      enforced && !off,
      'Its pods, Services, nodes and API are closed. Only DNS is open.',
      `${off ? 'Network policies are turned off for this cluster.' : why} The nodes reach the pods, Services and machines of this cluster.`,
      others && `${others} They can reach the addresses of this cluster's nodes and what it publishes there.`
    ),
    way('nodes', 'others', enforced, 'Closed, as the rest of this cluster. Their published API servers ask for a key.', `${why} The nodes reach those of other hosted clusters.`, ''),
    way(
      'nodes',
      'lan',
      enforced && !off && blocked.length > 0,
      `Closed for ${listWords(blocked)}${exceptions.length ? `, but open for ${listWords(exceptions)}` : ''}.`,
      blocked.length ? `${off ? 'Network policies are turned off for this cluster.' : why} So ${listWords(blocked)} are not blocked.` : 'Open. Cloister closes only the addresses of this cluster; storage, routers and other machines of your network can be reached from the nodes until you block their networks.'
    ),
    way('host', 'nodes', enforced, 'Other pods of this cluster cannot start a connection to the nodes.', `${why} Pods of this cluster reach the nodes.`),
  ];
}
