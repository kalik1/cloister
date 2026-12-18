// What a hosted cluster lets its pools choose, and what the console says before the operator refuses.

import { allowedNetworks, fullNetwork, missingNetworks, networkNameProblem, networkRefusal, runtimeClassNameProblem, runtimeClassRefusal } from './allowed';
import { attention } from './attention';
import { clusterProblems } from './clusterSpec';
import { conditionRows } from './conditions';
import { cond, CONFIG, host, hostedCluster, nodePool, NOW, PROVIDERS } from './fixtures';
import { nodesOf, spanWords } from './format';
import { approveAgain, byHand } from './hosts';
import { layers } from './isolation';
import { hostPhase, releasedFrom } from './phase';
import { poolProblems, problemOf, schemaOf } from './poolSpec';
import { formFields } from './schemaForm';
import { ANNOTATIONS } from './types';

/** The built-in provider with the settings the operator's own schema has for it. */
const provider = (name: string) => {
  const p = PROVIDERS.find(x => x.metadata.name === name)!;
  const more = { network: { type: 'string' }, evictionStrategy: { type: 'string', enum: ['None', 'LiveMigrate'] }, runtimeClassName: { type: 'string' } };
  return { ...p, spec: { ...p.spec, parametersSchema: { ...schemaOf(p), properties: { ...schemaOf(p)?.properties, ...more } } } };
};
const cluster = (isolation: object = {}) => hostedCluster('demo', { isolation: { allowSharedKernel: true, ...isolation } });

describe('networks and runtime classes a cluster allows', () => {
  it('a name alone is a network of the nodes namespace, on both sides', () => {
    expect(fullNetwork('demo', 'lan')).toBe('cloister-demo-nodes/lan');
    expect(fullNetwork('demo', 'net/lan')).toBe('net/lan');
    expect(allowedNetworks(cluster({ allowedNetworks: ['net/b', 'a', 'cloister-demo-nodes/a'] }))).toEqual(['cloister-demo-nodes/a', 'net/b']);
    expect(allowedNetworks(null)).toEqual([]);
  });

  it.each([
    ['the pod network is always fine', [], '', null],
    ['an allowed one', ['net/lan'], 'net/lan', null],
    ['allowed without its namespace', ['lan'], 'cloister-demo-nodes/lan', null],
    ['asked without its namespace', ['cloister-demo-nodes/lan'], 'lan', null],
    ['none is allowed', [], 'net/lan', /does not allow its nodes on the network net\/lan\. Who manages the cluster can add it/],
    ['another one is allowed', ['net/a'], 'net/lan', /does not allow/],
  ] as [string, string[], string, RegExp | null][])('network: %s', (_n, allowed, asked, want) => {
    const said = networkRefusal(cluster({ allowedNetworks: allowed }), asked);
    if (want) expect(said).toMatch(want);
    else expect(said).toBeNull();
  });

  it('runtime classes: only the named ones, and nothing is said without a cluster', () => {
    expect(runtimeClassRefusal(cluster({ allowedRuntimeClasses: ['kata'] }), 'kata')).toBeNull();
    expect(runtimeClassRefusal(cluster(), 'kata')).toMatch(/does not allow the runtime class kata/);
    expect(runtimeClassRefusal(cluster(), undefined)).toBeNull();
    expect(runtimeClassRefusal(null, 'kata')).toBeNull();
    expect(networkRefusal(undefined, 'net/lan')).toBeNull();
  });

  it('a pool says at its field what its cluster refuses', () => {
    const vm = (parameters: object) => poolProblems(nodePool('demo', 'w', { provider: 'vm', parameters }), { cluster: cluster({ allowedNetworks: ['net/lan'] }), provider: provider('vm'), existing: true });
    expect(problemOf(vm({ network: 'net/other' }), 'parameters.network')).toMatch(/does not allow/);
    expect(problemOf(vm({ network: 'net/lan', evictionStrategy: 'LiveMigrate' }), 'parameters.network')).toBeNull();
    expect(problemOf(vm({ network: 'net/lan', evictionStrategy: 'LiveMigrate' }), 'parameters.evictionStrategy')).toBeNull();
    expect(problemOf(vm({ evictionStrategy: 'LiveMigrate' }), 'parameters.evictionStrategy')).toMatch(/needs a network other than the pod network/);
    const pod = poolProblems(nodePool('demo', 'p', { provider: 'pod', parameters: { runtimeClassName: 'kata' } }), { cluster: cluster(), provider: provider('pod'), existing: true });
    expect(problemOf(pod, 'parameters.runtimeClassName')).toMatch(/runtime class kata/);
  });

  it('the cluster form refuses entries that could name nothing', () => {
    expect(networkNameProblem('net/lan')).toBeNull();
    expect(networkNameProblem('lan')).toBeNull();
    expect(networkNameProblem('a/b/c')).toMatch(/namespace\/name/);
    expect(networkNameProblem('Net/lan')).toMatch(/not the name of a network/);
    expect(runtimeClassNameProblem('kata-qemu')).toBeNull();
    expect(runtimeClassNameProblem('Kata')).toMatch(/runtime class/);
    const bad = clusterProblems({ cluster: cluster({ allowedNetworks: ['a/b/c'], allowedRuntimeClasses: ['X'] }), pools: [] }, { config: CONFIG, clusters: [], providers: PROVIDERS });
    expect(problemOf(bad, 'isolation.allowedNetworks')).toBeTruthy();
    expect(problemOf(bad, 'isolation.allowedRuntimeClasses')).toBeTruthy();
    const lbs = clusterProblems({ cluster: hostedCluster('demo', { addons: { loadBalancer: true, maxLoadBalancers: -1 } }), pools: [] }, { config: CONFIG, clusters: [], providers: PROVIDERS });
    expect(problemOf(lbs, 'addons.maxLoadBalancers')).toBe('Zero or more.');
  });

  it('names an allowed network that this cluster does not have', () => {
    expect(missingNetworks(cluster({ allowedNetworks: ['net/a', 'net/gone'] }), ['net/a'])).toEqual(['net/gone']);
    expect(missingNetworks(cluster({ allowedNetworks: ['net/a'] }), null)).toEqual([]);
  });

  it('a field named runtimeClassName is a runtime class without a hint', () => {
    const fields = formFields({ type: 'object', properties: { runtimeClassName: { type: 'string' }, other: { type: 'string' }, hinted: { type: 'string', 'x-cloister-widget': 'runtimeClass' } } });
    expect(fields.map(f => [f.key, f.widget])).toEqual([
      ['runtimeClassName', 'runtimeClass'],
      ['other', 'string'],
      ['hinted', 'runtimeClass'],
    ]);
  });
});

describe('a pool on a network that the policies do not bind', () => {
  const other = hostedCluster('demo', { isolation: { allowedNetworks: ['net/lan'] } }, { conditions: [cond('Isolated', 'False', 'Pool w puts its nodes on net/lan', 'OtherNetwork')] });
  const open = hostedCluster('demo', {}, { conditions: [cond('Isolated', 'False', 'A policy is missing', 'PolicyMissing')] });
  const found = (c: typeof other) => attention({ now: NOW, clusters: [c], pools: [], providers: PROVIDERS, hosts: [], media: [], config: CONFIG });

  it('is a fact about a choice: shown, not counted as a fault', () => {
    expect(found(other).some(a => /not fully isolated/.test(a.title))).toBe(false);
    expect(found(open).some(a => /not fully isolated/.test(a.title))).toBe(true);
    expect(conditionRows(other, NOW).find(r => r.type === 'Isolated')).toMatchObject({ tone: 'warn', state: 'In part' });
    expect(conditionRows(open, NOW).find(r => r.type === 'Isolated')).toMatchObject({ tone: 'warn', state: 'No' });
  });

  it('the isolation panel says it, and what the cluster lets its pools choose', () => {
    const ls = layers(other, [], PROVIDERS, CONFIG.status?.platform);
    expect(ls.find(l => l.id === 'other-network')).toMatchObject({ tone: 'warn', text: 'Pool w puts its nodes on net/lan' });
    expect(ls.find(l => l.id === 'allowed')?.text).toContain('the network net/lan for node VMs');
    expect(ls.some(l => l.title === 'The network is not closed yet')).toBe(false);
    const plain = layers(open, [], PROVIDERS, CONFIG.status?.platform);
    expect(plain.some(l => l.title === 'The network is not closed yet')).toBe(true);
    expect(plain.some(l => l.id === 'allowed' || l.id === 'other-network')).toBe(false);
  });
});

describe('a released machine waits for a new approval', () => {
  const recent = new Date(NOW - 30_000).toISOString();
  const old = new Date(NOW - 20 * 60_000).toISOString();
  const kept = (phase: 'Available' | 'Releasing', lastSeen: string) => ({ ...host('a', { phase, lastSeen, message: 'Ready for cloister-demo/demo only' }, { approved: false }), metadata: { name: 'a', namespace: 'cloister-system', annotations: { [ANNOTATIONS.approvedFor]: 'cloister-demo/demo' } } });
  const dirty = host('b', { phase: 'Discovered', lastSeen: recent, conditions: [cond('Clean', 'False', 'The disk of the old node is not erased')] }, { approved: false });
  const fresh = host('c', { phase: 'Discovered', lastSeen: recent }, { approved: false });

  it('knows a host that ran a node from one that never did', () => {
    expect(releasedFrom(kept('Available', recent))).toBe('demo');
    expect(releasedFrom(dirty)).toBe('');
    expect(releasedFrom(fresh)).toBeNull();
    expect(releasedFrom(host('d', {}, { approved: true }))).toBeNull();
    expect(approveAgain(fresh, NOW)).toBeNull();
  });

  it('says in its state what it waits for', () => {
    expect(hostPhase(kept('Available', recent))).toEqual({ tone: 'ok', word: 'Available for demo only' });
    expect(hostPhase(dirty)).toEqual({ tone: 'warn', word: 'Waits for approval again' });
    expect(hostPhase(fresh)).toEqual({ tone: 'warn', word: 'Waits for approval' });
    expect(byHand(dirty)).toMatch(/ran a node before/);
    expect(byHand(fresh)).toMatch(/Look at its hardware/);
  });

  it.each([
    ['something reports: the person vouches for the start', kept('Available', recent), true, /Approve it only if you powered it off/, /serves demo again/],
    ['nothing reports: start it from the media first', kept('Releasing', old), false, /Power it off and start it from a Cloister boot media first/, /serves demo again/],
    ['nobody had approved it: no cluster gets it', dirty, true, /Approve it only if/, /No cluster gets it/],
  ] as const)('%s', (_n, h, reports, first, last) => {
    const a = approveAgain(h, NOW)!;
    expect(a.reports).toBe(reports);
    expect(a.checks[0]).toMatch(first);
    expect(a.checks[1]).toMatch(/disk of its old node/);
    expect(a.checks[2]).toMatch(last);
  });
});

describe('a time span is rounded as a whole', () => {
  it.each([
    [7 * 86_400_000 - 60_000, '7 days'],
    [6 * 86_400_000 + 23.4 * 3_600_000, '6 days 23 hours'],
    [2 * 3_600_000 - 20_000, '2 hours'],
    [3_600_000 + 59.2 * 60_000, '1 hour 59 minutes'],
  ])('%d ms', (ms, want) => expect(spanWords(ms)).toBe(want));
});

describe('how many nodes are ready', () => {
  it.each([
    [0, 1, '0 of 1 node'],
    [2, 3, '2 of 3 nodes'],
    [0, 0, 'no nodes'],
    [1, 0, '1 of 0 nodes'],
  ])('%d of %d', (ready, desired, want) => expect(nodesOf(ready, desired)).toBe(want));
});
