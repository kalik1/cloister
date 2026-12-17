import { CONFIG, hostedCluster } from './fixtures';
import { paths } from './reach';
import { HostedCluster } from './types';

const platform = CONFIG.status!.platform;
const way = (c: HostedCluster, from: string, to: string, p = platform) => paths(c, p).find(x => x.from === from && x.to === to)!;

describe('who can reach whom', () => {
  it('behind its wall: this cluster, the others and etcd are closed, the internet is open', () => {
    const c = hostedCluster('a');
    expect(['host', 'others', 'etcd', 'internet', 'lan'].map(to => way(c, 'nodes', to).state)).toEqual(['closed', 'closed', 'closed', 'open', 'closed']);
  });

  it('the local network is a gap until somebody blocks it, with the exceptions told', () => {
    expect(way(hostedCluster('a', { isolation: {} }), 'nodes', 'lan').state).toBe('gap');
    expect(way(hostedCluster('a', { isolation: { blockedCIDRs: ['10.0.0.0/8'], allowedCIDRs: ['10.1.1.1/32'] } }), 'nodes', 'lan').text).toBe('Closed for 10.0.0.0/8, but open for 10.1.1.1/32.');
  });

  it('says why when the wall is open', () => {
    expect(way(hostedCluster('a'), 'nodes', 'host', { ...platform, networkPolicyEngine: undefined }).text).toContain('Nothing on this cluster enforces');
    expect(way(hostedCluster('a', { isolation: { networkPolicies: false } }), 'nodes', 'host')).toMatchObject({ state: 'gap', text: expect.stringContaining('turned off') });
  });

  it('says who may connect to the API server', () => {
    expect(way(hostedCluster('a', { endpoint: { type: 'LoadBalancer', allowedCIDRs: ['192.0.2.0/24'] } }), 'people', 'api').text).toContain('Only from 192.0.2.0/24.');
  });
});
