// A cluster that is ready and waits for its nodes: usable, not finished, not broken. And the operator's words put plainly.

import { attention, summarize } from './attention';
import { conditionRows } from './conditions';
import { cond, CONFIG, host, hostedCluster, machine, nodePool, NOW, PROVIDERS } from './fixtures';
import { parseQuantity } from './format';
import { lifeSteps } from './machines';
import { clusterPhase, hostConditionTone, machinePhase, poolConditionTone, poolPhase, poolSays } from './phase';
import { plain } from './plain';
import { planOf } from './plan';
import { statusReason } from './tasks';
import { HostedCluster } from './types';
import { verdict } from './verdict';

const wait = (name: string, ready: number, desired: number): HostedCluster =>
  hostedCluster(name, { etcd: { replicas: 1 } }, {
    nodes: { ready, desired },
    conditions: [cond('ControlPlaneReady', 'True'), cond('EtcdReady', 'True'), cond('NodesReady', 'False', `${ready} of ${desired} nodes are ready. Not settled: racks`), cond('AddonsReady', 'False', 'x waits for a node'), cond('Isolated', 'False', 'No policy'), cond('BackupReady', 'False', 'Snapshots of etcd are off', 'TurnedOff')],
  });
const found = (c: HostedCluster, now = NOW) => attention({ now, clusters: [c], pools: [], providers: [], hosts: [], media: [], config: CONFIG });

describe('a cluster that waits for its nodes', () => {
  it.each([
    ['one', [wait('a', 0, 1)], 'a is ready, and waits for a node.'],
    ['one of two', [wait('a', 0, 3), hostedCluster('b')], 'Both clusters are ready. a waits for 3 nodes.'],
    ['several', [wait('a', 0, 1), wait('b', 1, 2)], 'Both clusters are ready. a and b wait for nodes.'],
    ['none', [hostedCluster('a')], 'a is ready.'],
  ])('the sentence: %s', (_n, list, want) => expect(verdict(list)).toBe(want));

  it('says the same at the top, in the list and in the plan', () => {
    const c = wait('a', 0, 1);
    expect(clusterPhase(c)).toEqual({ tone: 'move', word: 'Ready, waits for a node' });
    expect(summarize([c], []).text).toBe('a is ready, and waits for a node');
    expect(summarize([c, wait('b', 1, 3)], []).text).toBe('2 clusters wait for nodes');
    expect(planOf(c, [], { providers: PROVIDERS }).court).toBe('ok');
  });

  it('needs a person only when it takes long', () => {
    const late = (c: HostedCluster, now?: number) => found(c, now).filter(a => a.key === 'a/slow').map(a => a.title);
    expect(late(wait('a', 0, 1))).toEqual([]);
    expect(late(wait('a', 0, 1), NOW + 10 * 60_000)).toEqual(['a has waited for a node for 40 minutes']);
  });

  it('its conditions: nodes and add-ons are not there yet, snapshots are off by choice, the wall is a fault', () => {
    const rows = Object.fromEntries(conditionRows(wait('a', 0, 1), NOW).map(r => [r.type, `${r.tone} ${r.state}`]));
    expect(rows).toMatchObject({ NodesReady: 'move Not yet', AddonsReady: 'move Not yet', BackupReady: 'idle Off', Isolated: 'warn No', EtcdReady: 'ok Yes' });
    const lost = wait('a', 1, 2);
    lost.status!.phase = 'Degraded';
    expect(conditionRows(lost, NOW).find(r => r.type === 'NodesReady')!.tone).toBe('warn');
  });
});

describe('conditions of what is on its way', () => {
  const no = cond('Joined', 'False');
  it('a host that is being installed, and one that is used, have no fault', () => {
    expect(hostConditionTone(host('h', { phase: 'Installing' }), no)).toBe('move');
    expect(hostConditionTone(host('h', { phase: 'Offline' }), no)).toBe('warn');
    expect(hostConditionTone(host('h', { phase: 'Joined', claimedBy: { cluster: 'a', namespace: 'cloister-a', pool: 'w', machine: 'm' } }), cond('Clean', 'False'))).toBe('idle');
  });
  it('a pool that scales is not ready yet', () => {
    expect(poolConditionTone(nodePool('a', 'w', {}, { phase: 'Scaling' }), no)).toBe('move');
    expect(poolConditionTone(nodePool('a', 'w', {}, { phase: 'Degraded' }), no)).toBe('warn');
  });
});

describe('plain words', () => {
  it.each([
    ['0 of 1 nodes are ready. racks-x: Waiting for a Node with spec.providerID cloister://metal/lab/racks-x to exist', '0 of 1 node is ready. racks-x has not joined yet'],
    ['Waiting for a Node with spec.providerID a://b to exist', 'It has not joined yet'],
    ['x: Node.Ready: container runtime network not ready: NetworkReady=false reason:NetworkPluginNotReady message:Network plugin returns error: cni plugin not initialized', 'x: its pod network is starting'],
    ['2 of 3 nodes are ready', '2 of 3 nodes are ready'],
    [undefined, undefined],
  ])('%s', (said, want) => expect(plain(said as string)).toBe(want));

  it('reads what the metrics server measures in billionths', () => {
    expect(parseQuantity('5564370n')).toBeCloseTo(0.00556, 4);
    expect(parseQuantity('250u')).toBeCloseTo(0.00025);
  });
});

describe('a node that has just started, a pool that only gets smaller', () => {
  const young = machine('a', { ready: false, createdAt: new Date(NOW - 60_000).toISOString() });
  const old = machine('a', { ready: false });

  it('a new node is starting, an old one that is not ready needs a look', () => {
    expect(machinePhase(young, NOW)).toEqual({ tone: 'move', word: 'Starting' });
    expect(machinePhase(old, NOW)).toEqual({ tone: 'warn', word: 'Running, node not ready' });
    expect(lifeSteps(young, NOW).map(s => s.state)).toEqual(['done', 'done', 'done', 'now']);
    expect(lifeSteps(old, NOW).map(s => s.state)).toEqual(['done', 'done', 'done', 'failed']);
  });

  it.each([
    ['one leaves, the rest is up to date', 1, [machine('a'), machine('b', { phase: 'Deleting' })], 'Removing nodes', 'b: The node is being removed'],
    ['one is old: a real replacement', 2, [machine('a', { upToDate: false }), machine('b', { phase: 'Deleting' }), machine('c')], 'Replacing nodes', 'Replacing nodes: 1 of 1 are up to date. b: The node is being removed'],
    ['nobody leaves', 2, [machine('a'), machine('b')], 'Replacing nodes', 'Replacing nodes: 1 of 1 are up to date. b: The node is being removed'],
  ])('%s', (_n, replicas, machines, word, says) => {
    const p = nodePool('a', 'w', { replicas }, { phase: 'Updating', message: 'Replacing nodes: 1 of 1 are up to date. b: The node is being removed', machines });
    expect(poolPhase(p).word).toBe(word);
    expect(poolSays(p)).toBe(says);
  });

  it('the count is not said twice, and tasks speak plainly', () => {
    expect(poolSays(nodePool('a', 'w', {}, { phase: 'Scaling', message: '1 of 2 nodes are ready. w-1: Waiting for a Node with spec.providerID pod://x to exist' }))).toBe('w-1 has not joined yet');
    expect(poolSays(nodePool('a', 'w', {}, { phase: 'Scaling', message: '0 of 1 nodes are ready' }))).toBe('');
    expect(poolSays(null)).toBe('');
    expect(statusReason({ metadata: { name: 'a' }, status: { message: '0 of 1 nodes are ready' } })).toBe('0 of 1 node is ready');
  });
});
