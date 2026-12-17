import { cond, CONFIG, hostedCluster } from './fixtures';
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

  it('without an engine nothing is closed', () => {
    const open = { ...platform, networkPolicyEngine: undefined };
    const c = hostedCluster('a');
    expect(['host', 'others', 'etcd', 'lan'].map(to => way(c, 'nodes', to, open).state)).toEqual(['gap', 'gap', 'gap', 'gap']);
    expect(way(c, 'nodes', 'host', open).text).toContain('Nothing on this cluster enforces');
  });

  it('with policies turned off only the way out is open: the database, the other clusters and the way in stay closed', () => {
    const c = hostedCluster('a', { isolation: { networkPolicies: false } }, { conditions: [cond('Isolated', 'False', 'Turned off.')] });
    expect(way(c, 'nodes', 'host')).toMatchObject({ state: 'gap', text: expect.stringContaining('turned off') });
    expect([way(c, 'nodes', 'lan').state, way(c, 'nodes', 'etcd').state, way(c, 'nodes', 'others').state, way(c, 'host', 'nodes').state]).toEqual(['gap', 'closed', 'closed', 'closed']);
  });

  it('physical nodes are not bound by the policies of this cluster', () => {
    const at = (all: boolean) => paths(hostedCluster('a'), platform, { pools: ['rack'], all }).find(p => p.to === 'host' && p.from === 'nodes')!;
    expect(at(true)).toMatchObject({ state: 'gap', text: expect.stringMatching(/^The nodes of rack are machines on your own network/) });
    expect(at(false).text).toContain('Only DNS is open. The nodes of rack');
    expect(paths(hostedCluster('a'), platform, { pools: ['rack'], all: true }).find(p => p.to === 'etcd' && p.from === 'nodes')!.state).toBe('closed');
  });

  it('says who may connect to the API server', () => {
    expect(way(hostedCluster('a', { endpoint: { type: 'LoadBalancer', allowedCIDRs: ['192.0.2.0/24'] } }), 'people', 'api').text).toContain('Only from 192.0.2.0/24.');
  });
});
