import { ClusterContext, ClusterDraft, clusterProblems, draftFootprint, endpointChoices, firstBlocker, isolationVerdict, lanClosed, newDraft, outsideWords, PRIVATE_RANGES, renamed, sharedRanges, tidy, uniqueRanges, withLan, withProvider, withSize } from './clusterSpec';
import { configEffects, configProblems } from './clusterSpecConfig';
import { creationOf } from './clusterSpecSteps';
import { setAt } from './schemaForm';
import { CloisterConfig, Condition, HostedCluster, NodePool, NodeProvider } from './types';

const GIB = 2 ** 30;
const provider = (name: string, o: Partial<NodeProvider['spec']>): NodeProvider => ({ metadata: { name }, spec: { displayName: name, type: 'BuiltIn', isolation: { level: 'VirtualMachine' }, ...o }, status: { ready: true } });
const vm = provider('vm', { driver: 'vm' });
const pod = provider('pod', { driver: 'pod', isolation: { level: 'SharedKernel' } });
const metal = provider('metal', { driver: 'metal', isolation: { level: 'Machine' } });
const aws = provider('aws', { type: 'ClusterAPI', isolation: { level: 'External' } });
const providers = [vm, pod, metal, aws];
const config: CloisterConfig = {
  metadata: { name: 'cloister' },
  spec: { defaults: { sshAuthorizedKeys: ['ssh-ed25519 AAAA me'] } },
  status: {
    kubernetesVersions: ['v1.33.6', 'v1.34.2'],
    platform: { managementCIDRs: ['10.100.0.0/16', '192.168.6.0/24'], networkPolicyEngine: 'Calico', traefik: true, ingressDomain: 'apps.example.org', nodeAddress: '192.168.6.200' },
  },
};
const ctx = (o: Partial<ClusterContext> = {}): ClusterContext => ({ config, providers, clusters: [], namespaces: [], ...o });
const draft = (o = {}) => newDraft({ name: 'demo', config, provider: vm, ...o });
const spec = (d: ClusterDraft, path: string, value: unknown): ClusterDraft => ({ ...d, cluster: { ...d.cluster, spec: setAt(d.cluster.spec, path.split('.'), value) } });

describe('the local network', () => {
  const base = draft().cluster.spec;
  it('closes to the nodes and opens again, and other blocked networks stay', () => {
    const own = { ...base, isolation: { ...base.isolation, blockedCIDRs: ['203.0.113.0/24'], allowedCIDRs: ['192.168.1.10/32'] } };
    const closed = withLan(own, true);
    expect([lanClosed(own), lanClosed(closed)]).toEqual([false, true]);
    expect(closed.isolation?.blockedCIDRs).toEqual([...PRIVATE_RANGES, '203.0.113.0/24']);
    expect(withLan(closed, false).isolation).toEqual(own.isolation);
  });
  it('leaves nothing behind when it opens', () => expect(withLan(withLan({ ...base, isolation: undefined }, true), false)).not.toHaveProperty('isolation'));
  it('is named in the verdict as long as it is open', () => {
    const words = (d: ClusterDraft) => isolationVerdict(d, providers, config.status?.platform).points.join(' ');
    expect(words(draft())).toMatch(/internet and your local network, not this cluster/);
    expect(words({ ...draft(), cluster: { ...draft().cluster, spec: withLan(base, true) } })).toMatch(/not this cluster or your local network/);
  });
});

describe('nodes the network policies do not bind', () => {
  const on = (...ps: NodeProvider[]): ClusterDraft => ({ ...draft(), pools: ps.map(p => ({ ...draft().pools[0], metadata: { name: `in-${p.metadata.name}` }, spec: { ...draft().pools[0].spec, provider: p.metadata.name } })) });
  it.each<[string, NodeProvider[], RegExp | null, RegExp | null]>([
    ['virtual machines: none', [vm], null, null],
    ['only physical', [metal], /^Physical nodes stand on your own network: only its firewalls limit them/, null],
    ['mixed: names the pools', [vm, metal], /^The nodes of in-metal stand/, null],
    ['only a cloud', [aws], null, /^These nodes run in another place/],
    ['all three', [vm, metal, aws], /in-metal stand/, /in-aws run/],
  ])('%s', (_what, ps, physical, elsewhere) => {
    const w = outsideWords(on(...ps).pools, providers);
    for (const [got, want] of [[w.physical, physical], [w.elsewhere, elsewhere]] as const) want ? expect(got).toMatch(want) : expect(got).toBeNull();
  });
  it('the verdict never says they are kept from this cluster', () => {
    const verdict = (d: ClusterDraft) => isolationVerdict(d, providers, config.status?.platform);
    const alone = verdict(on(metal));
    expect(alone.tone).toBe('warn');
    expect(alone.points.join(' ')).not.toMatch(/not this cluster/);
    expect(verdict(on(vm, metal)).points.join(' ')).toMatch(/Nodes that run here reach .* not this cluster/);
    expect(verdict(on(aws)).tone).toBe('ok');
  });
});

describe('a new draft', () => {
  it("sends only settings the provider's schema has", () => {
    const thin = provider('pod', { driver: 'pod', parametersSchema: { type: 'object', properties: { cpu: { type: 'string' } } } });
    expect(newDraft({ name: 'demo', config, provider: thin }).pools[0].spec.parameters).toEqual({ cpu: '2' });
  });

  it('is complete and valid with nothing typed but a name', () => {
    const d = draft();
    expect(firstBlocker(d, ctx())).toBeNull();
    expect(d.cluster.spec).toMatchObject({ kubernetesVersion: 'v1.34.2', endpoint: { type: 'NodePort' }, networking: { podCIDR: '10.244.0.0/16', serviceCIDR: '10.112.0.0/16' } });
    expect(d.pools[0]).toMatchObject({ metadata: { name: 'workers', namespace: 'cloister-demo' }, spec: { clusterName: 'demo', provider: 'vm', replicas: 1, parameters: { cores: 2, memory: '4Gi' }, sshAuthorizedKeys: ['ssh-ed25519 AAAA me'] } });
  });
  it('moves its networks away from those of this cluster', () => {
    const c: CloisterConfig = { ...config, status: { ...config.status, platform: { nodeAddress: '192.0.2.1', managementCIDRs: ['10.244.0.0/16', '10.112.0.0/12'] } } };
    const d = newDraft({ name: 'demo', config: c, provider: vm });
    expect(d.cluster.spec.networking?.podCIDR).toBe('10.255.0.0/16');
    expect(d.cluster.spec.networking?.serviceCIDR).toBe('10.254.0.0/16');
    expect(firstBlocker(d, ctx({ config: c }))).toBeNull();
  });
  it('is renamed with its pools', () => {
    const d = renamed(draft(), 'shop');
    expect([d.cluster.metadata.name, d.pools[0].metadata.namespace, d.pools[0].spec.clusterName]).toEqual(['shop', 'cloister-shop', 'shop']);
  });
  it('takes a size, in the words of each provider', () => {
    const d = withSize(draft(), 'team', providers);
    expect(d.cluster.spec).toMatchObject({ controlPlane: { replicas: 2 }, etcd: { replicas: 3, snapshots: { enabled: true } }, deletionProtection: true });
    expect(d.pools[0].spec).toMatchObject({ replicas: 3, parameters: { cores: 4, memory: '8Gi' } });
    const small = withSize(d, 'try', providers);
    expect(small.cluster.spec.deletionProtection).toBeUndefined();
    expect(small.cluster.spec.etcd?.snapshots).toBeUndefined();
    expect(withProvider(d, pod, 'team').pools[0].spec.parameters).toEqual({ cpu: '4', memory: '8Gi', diskSize: '40Gi' });
    expect(withProvider(d, metal, 'team').pools[0].spec.parameters).toBeUndefined();
  });
  it('an external provider owns the whole cluster, and gives it back', () => {
    const two = { ...draft(), pools: [...draft().pools, { ...draft().pools[0], metadata: { name: 'more' } }] };
    const out = withProvider(two, aws, 'try');
    expect([out.cluster.spec.infrastructureProvider, out.pools.length]).toEqual(['aws', 1]);
    expect(withProvider(out, vm, 'try').cluster.spec.infrastructureProvider).toBeUndefined();
  });
  it('a consent to share the kernel does not stay behind', () => {
    const d = spec(withProvider(draft(), pod, 'try'), 'isolation.allowSharedKernel', true);
    expect(firstBlocker(d, ctx())).toBeNull();
    expect(withProvider(d, vm, 'try').cluster.spec.isolation).toBeUndefined();
  });
});

describe('problems', () => {
  it.each<[string, string, unknown, string, RegExp]>([
    ['pods over a network of this cluster', 'networking.podCIDR', '10.100.0.0/18', 'networking.podCIDR', /10\.100\.0\.0\/16.*Free: 10\.255/],
    ['services over the LAN', 'networking.serviceCIDR', '192.168.0.0/16', 'networking.serviceCIDR', /192\.168\.6\.0\/24/],
    ['services over pods', 'networking.serviceCIDR', '10.244.128.0/20', 'networking.serviceCIDR', /overlaps the pod network/],
    ['a service network too large', 'networking.serviceCIDR', '11.0.0.0/8', 'networking.serviceCIDR', /between \/12 and \/24/],
    ['IPv6', 'networking.serviceCIDR', 'fd00::/112', 'networking.serviceCIDR', /IPv4/],
    ['a small pod network', 'networking.podCIDR', '10.244.0.0/24', 'networking.podCIDR', /\/22 or larger/],
    ['a domain without a dot', 'networking.dnsDomain', 'local', 'networking.dnsDomain', /dot/],
    ['a flag Cloister sets', 'controlPlane.apiServer.extraArgs', ['--etcd-servers=x'], 'controlPlane.apiServer.extraArgs', /itself/],
    ['an exception into this cluster', 'isolation.allowedCIDRs', ['192.168.6.5'], 'isolation.allowedCIDRs', /always blocked/],
    ['a network that is not one', 'isolation.blockedCIDRs', ['lan'], 'isolation.blockedCIDRs', /lan is not a network/],
    ['an even etcd', 'etcd.replicas', 2, 'etcd.replicas', /majority/],
    ['a tiny etcd', 'etcd.size', '100Mi', 'etcd.size', /At least 1Gi/],
    ['a bad schedule', 'etcd.snapshots', { enabled: true, schedule: 'daily' }, 'etcd.snapshots.schedule', /five fields/],
    ['a node port out of range', 'endpoint.port', 8443, 'endpoint.port', /30000/],
    ['no load balancer here', 'endpoint.type', 'LoadBalancer', 'endpoint.type', /MetalLB/],
    ['a flag without dashes', 'controlPlane.apiServer.extraArgs', ['v=4'], 'controlPlane.apiServer.extraArgs', /--name=value/],
    ['a request over its limit', 'controlPlane.apiServer.resources', { requests: { memory: '2Gi' }, limits: { memory: '1Gi' } }, 'controlPlane.apiServer.resources', /more than the limit/],
    ['an issuer without TLS', 'controlPlane.oidc', { issuerURL: 'http://x', clientID: 'k' }, 'controlPlane.oidc.issuerURL', /https/],
    ['a quota below the pools', 'isolation.quota', { memory: '2Gi' }, 'isolation.quota.memory', /ask for 4\.00 GiB/],
    ['a service account without its namespace', 'access.admins', [{ kind: 'ServiceAccount', name: 'ci' }], 'access.admins', /namespace/],
    ['no version', 'kubernetesVersion', '', 'kubernetesVersion', /Choose/],
  ])('%s', (_n, path, value, field, re) => {
    const p = clusterProblems(spec(draft(), path, value), ctx());
    expect(p.map(x => x.field)).toContain(field);
    expect(p.find(x => x.field === field)?.text).toMatch(re);
  });
  it.each<[string, RegExp | null]>([
    ['0 */6 * * *', null],
    ['30 1 * * mon-fri', null],
    ['@daily', null],
    ['@every 6h', null],
    ['  0 2 * * *  ', null],
    ['0 25 * * *', /Kubernetes refuses it \(.*25.*23/],
    ['61 * * * *', /Kubernetes refuses it \(.*61.*59/],
    ['a b c d e', /Kubernetes refuses it/],
    ['0 2 * *', /expected exactly 5 fields, found 4/],
    ['@sometimes', /unrecognized descriptor/],
    ['@every soon', /Kubernetes refuses it/],
    ['CRON_TZ=Europe/Rome 0 2 * * *', /without a time zone.*UTC/],
    ['TZ=UTC 0 2 * * *', /without a time zone/],
  ])('the schedule of the snapshots: %s', (schedule, re) => {
    const said = clusterProblems(spec(draft(), 'etcd.snapshots', { enabled: true, schedule }), ctx()).find(x => x.field === 'etcd.snapshots.schedule')?.text ?? null;
    if (re) expect(said).toMatch(re);
    else expect(said).toBeNull();
  });
  it('a taken name, a reserved one, and a namespace left behind', () => {
    const other: HostedCluster = { metadata: { name: 'demo' }, spec: { kubernetesVersion: 'v1.34.2' } };
    expect(firstBlocker(draft(), ctx({ clusters: [other] }))).toMatch(/exists already/);
    expect(firstBlocker(renamed(draft(), 'system'), ctx())).toMatch(/reserved/);
    expect(firstBlocker(draft(), ctx({ namespaces: ['cloister-demo-nodes'] }))).toBeNull();
    expect(clusterProblems(draft(), ctx({ namespaces: ['cloister-demo-nodes'] }))[0]).toMatchObject({ warn: true, text: expect.stringMatching(/cloister-demo-nodes/) });
  });
  it('a pod network with fewer nodes than the pools may have', () => {
    const d = spec(draft(), 'networking.podCIDR', '10.244.0.0/22');
    const big = { ...d, pools: [{ ...d.pools[0], spec: { ...d.pools[0].spec, autoscaling: { min: 1, max: 9 } } }] };
    expect(clusterProblems(d, ctx())).toEqual([]);
    expect(clusterProblems(big, ctx())[0].text).toMatch(/Room for 4 nodes.*may have 9/);
  });
  it('a version Cloister does not offer is a warning, going back is refused', () => {
    expect(clusterProblems(spec(draft(), 'kubernetesVersion', 'v1.36.0'), ctx())[0].warn).toBe(true);
    const d = draft();
    expect(clusterProblems(spec(d, 'kubernetesVersion', 'v1.33.6'), ctx({ existing: d.cluster }))[0].text).toMatch(/never goes back/);
  });
  it('a pool problem is named with its pool', () => {
    const d = withProvider(draft(), pod, 'try');
    expect(firstBlocker(d, ctx())).toMatch(/^Pool workers: .*kernel/);
  });
  it('a node port another cluster uses', () => {
    const other: HostedCluster = { metadata: { name: 'old' }, spec: { kubernetesVersion: 'v1.34.2' }, status: { endpoint: 'https://192.168.6.200:31000' } };
    expect(clusterProblems(spec(draft(), 'endpoint.port', 31000), ctx({ clusters: [other] }))[0].text).toBe('old uses this port.');
  });
});

describe('networks of other hosted clusters', () => {
  const old: HostedCluster = { metadata: { name: 'old' }, spec: { kubernetesVersion: 'v1.34.2' } };
  it('names those that share a range, and finds ranges nobody uses', () => {
    expect(sharedRanges(draft().cluster.spec, 'demo', [old])).toEqual(['old']);
    const r = uniqueRanges({ config, clusters: [old] }, 'demo');
    expect(sharedRanges({ kubernetesVersion: '', networking: r }, 'demo', [old])).toEqual([]);
  });
});

describe('a cluster that runs', () => {
  it.each<[string, unknown]>([
    ['networking.podCIDR', '10.245.0.0/16'],
    ['networking.cni', 'Flannel'],
    ['endpoint.type', 'LoadBalancer'],
    ['endpoint.port', 31000],
    ['etcd.replicas', 3],
    ['etcd.size', '8Gi'],
    ['etcd.storageClassName', 'fast'],
  ])('keeps its %s', (path, value) => {
    const d = draft();
    expect(clusterProblems(d, ctx({ existing: d.cluster }))).toEqual([]);
    expect(clusterProblems(spec(d, path, value), ctx({ existing: d.cluster })).find(p => p.field === path)?.text).toMatch(/cannot change|keep the/);
  });
});

describe('the endpoint', () => {
  it('offers what the platform has, with the reason for the rest', () => {
    const c = endpointChoices(config.status!.platform, config, 'demo', [vm]);
    expect(c.map(x => [x.type, x.reason === null])).toEqual([['NodePort', true], ['LoadBalancer', false], ['Passthrough', true]]);
    expect(c[2].text).toMatch(/api\.demo\.apps\.example\.org/);
    expect(endpointChoices(config.status!.platform, config, 'demo', [metal])[2].reason).toMatch(/metal cannot use it/);
    expect(endpointChoices({ traefik: true }, null, 'demo')[2].reason).toMatch(/Settings/);
  });
});

describe('isolation', () => {
  const platform = config.status!.platform;
  it('says what separates the nodes, and the gap first', () => {
    expect(isolationVerdict(draft(), providers, platform)).toMatchObject({ tone: 'ok', title: 'Well isolated' });
    const p = isolationVerdict(withProvider(draft(), pod, 'try'), providers, platform);
    expect([p.tone, p.points[0]]).toEqual(['warn', expect.stringMatching(/kernel/)]);
    expect(isolationVerdict(draft(), providers, { ...platform, networkPolicyEngine: '' }).tone).toBe('warn');
    expect(isolationVerdict(spec(draft(), 'isolation.networkPolicies', false), providers, platform).tone).toBe('err');
  });
});

describe('what it takes', () => {
  it('control plane and nodes apart', () => {
    const f = draftFootprint(withSize(draft(), 'team', providers), providers);
    expect(f.nodes).toEqual({ cpu: 12, memory: 24 * GIB, storage: 120 * GIB });
    expect(f.controlPlane.storage).toBe(29 * GIB);
    expect(draftFootprint(withProvider(draft(), metal, 'try'), providers).nodes.memory).toBe(0);
  });
  it('is sent without empty parts', () => expect(tidy({ metadata: {}, spec: { a: undefined, b: [], c: {}, d: { e: false, f: '' } } })).toEqual({ metadata: {}, spec: { d: { e: false, f: '' } } }));
});

describe('the creation, step by step', () => {
  const t0 = Date.parse('2026-01-01T00:00:00Z');
  const ok = (type: string): Condition => ({ type, status: 'True', lastTransitionTime: '2026-01-01T00:01:00Z' });
  const cluster = (conditions: Condition[], phase: any = 'Provisioning'): HostedCluster => ({ metadata: { name: 'demo', creationTimestamp: '2026-01-01T00:00:00Z' }, spec: { kubernetesVersion: 'v1.34.2' }, status: { phase, conditions, message: 'boom' } });
  const pool = (ready: number, phase: any = 'Scaling'): NodePool => ({ metadata: { name: 'workers' }, spec: { clusterName: 'demo', provider: 'vm', replicas: 2 }, status: { phase, readyReplicas: ready, message: 'no room', machines: [{ name: 'a', ready: false, upToDate: true, message: 'Booting' }] } });
  const states = (c: HostedCluster, p: NodePool[]) => creationOf(c, p, t0).steps.map(s => s.state);
  it('starts with the first step', () => expect(states(cluster([]), [pool(0)])).toEqual(['running', 'waiting', 'waiting', 'waiting', 'waiting', 'waiting', 'waiting']));
  it('nodes and add-ons run together once the control plane is there', () => {
    const c = cluster(['EngineReady', 'NamespaceReady', 'EtcdReady', 'EndpointReady', 'ControlPlaneReady'].map(ok));
    const x = creationOf(c, [pool(1)], t0);
    expect(x.steps.map(s => s.state)).toEqual(['done', 'done', 'done', 'done', 'done', 'running', 'running']);
    expect(x.steps[5]).toMatchObject({ text: '1 of 2 nodes ready', message: 'Booting' });
    expect([x.usable, x.ready, x.done]).toEqual([true, false, 5]);
  });
  it('is ready with every node', () => {
    const c = cluster(['EngineReady', 'NamespaceReady', 'EtcdReady', 'EndpointReady', 'ControlPlaneReady', 'AddonsReady'].map(ok), 'Ready');
    expect(creationOf(c, [pool(2, 'Ready')], t0)).toMatchObject({ ready: true, quietMinutes: null });
  });
  it('a failure and a blocked pool show where and why', () => {
    expect(creationOf(cluster([ok('EngineReady')], 'Failed'), [], t0).steps[1]).toMatchObject({ state: 'problem', message: 'boom' });
    expect(creationOf(cluster([]), [pool(0, 'Blocked')], t0).steps[5]).toMatchObject({ state: 'problem', message: 'no room' });
  });
  it('says when nothing moved for long', () => expect(creationOf(cluster([ok('EngineReady')]), [], t0 + 21 * 60_000).quietMinutes).toBe(20));
});

describe('the settings', () => {
  it('finds what is wrong', () => {
    expect(configProblems(undefined)).toEqual([]);
    const p = configProblems({ defaults: { kubernetesVersion: '1.34' }, managementCIDRs: ['x'], ingressDomain: 'https://a.b', nodeAddress: 'a b', metal: { externalURL: 'http://x', mediaLifetimeHours: 0 } });
    expect(p.map(x => x.field)).toEqual(['defaults.kubernetesVersion', 'managementCIDRs', 'nodeAddress', 'ingressDomain', 'metal.externalURL', 'metal.mediaLifetimeHours']);
  });
  it('says what a change does', () => {
    expect(configEffects({}, {}, 0)).toEqual([]);
    expect(configEffects({}, { metal: { enabled: true } }, 0)[0]).toMatch(/boot server starts/);
    expect(configEffects({ metal: { enabled: true } }, {}, 2)[0]).toMatch(/stops.*cannot be wiped/);
    expect(configEffects({ metal: { enabled: true } }, { metal: { enabled: true, stream: 'next' } }, 0)[0]).toMatch(/restarts/);
  });
});
