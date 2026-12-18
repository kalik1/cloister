// The sentences the pages say, from the same fixtures: phases, isolation, conditions, attention, the verdict.

import { attention, AttentionInput, summarize } from './attention';
import { conditionRows } from './conditions';
import { cond, CONFIG, fixtureLists, host, hostedCluster, machine, nodePool, NOW, PROVIDERS } from './fixtures';
import { clusterLevel, isolationSentence, layers, networkWall, weakest } from './isolation';
import { clusterPhase, hostPhase, machinePhase, poolPhase, worst } from './phase';
import { verdict } from './verdict';

const platform = CONFIG.status!.platform;
const input = (over: Partial<AttentionInput> = {}): AttentionInput => ({ now: NOW, clusters: [], pools: [], providers: [], hosts: [], media: [], config: CONFIG, ...over });
const keys = (i: Partial<AttentionInput>) => attention(input(i)).map(a => `${a.tone} ${a.key}`);
const snapshot = (result: 'Failed' | 'Succeeded', time: string) => ({ clusters: [hostedCluster('a', {}, { etcd: { desired: 1, ready: 1, lastSnapshot: { result, time } } })] });

describe('phases', () => {
  it('an object being deleted says so whatever its phase; one without a status waits', () => {
    const c = hostedCluster('a');
    expect(clusterPhase({ ...c, metadata: { ...c.metadata, deletionTimestamp: 'x' } }).word).toBe('Deleting');
    expect(clusterPhase({ ...c, status: undefined }).tone).toBe('idle');
    expect(poolPhase(null).word).toBe('Waiting to start');
  });

  it('a machine that runs with a node that is not ready needs a look', () => {
    expect(machinePhase(machine('a')).tone).toBe('ok');
    expect(machinePhase(machine('a', { ready: false })).tone).toBe('warn');
    expect(machinePhase(machine('a', { phase: 'Failed', ready: false })).tone).toBe('err');
  });

  it('a discovered host asks for a person; the worst tone wins', () => {
    expect(hostPhase(host('h', { phase: 'Discovered' }))).toEqual({ tone: 'warn', word: 'Waits for approval' });
    expect(worst(['ok', 'move', 'err', 'idle'])).toBe('err');
  });
});

describe('isolation, said as it is', () => {
  it('the level is the weakest pool', () => {
    expect(weakest(['Machine', 'SharedKernel', 'VirtualMachine'])).toBe('SharedKernel');
    expect(weakest([])).toBeNull();
    const c = hostedCluster('a', {}, { isolation: undefined });
    expect(clusterLevel(c, [nodePool('a', 'x'), nodePool('a', 'y', { provider: 'pod' })], PROVIDERS)).toBe('SharedKernel');
  });

  it.each([
    ['on and enforced', hostedCluster('a'), platform, true],
    ['turned off', hostedCluster('a', { isolation: { networkPolicies: false } }), platform, false],
    ['written, not enforced', hostedCluster('a'), { ...platform, networkPolicyEngine: undefined }, false],
    ['not ready yet', hostedCluster('a', {}, { conditions: [cond('Isolated', 'False')] }), platform, false],
    ['not known', hostedCluster('a', {}, { conditions: [] }), undefined, null],
  ])('the network wall: %s', (_n, x, p, want) => expect(networkWall(x, p)).toBe(want));

  it('names the pools that share the kernel, and the sentence says the worst', () => {
    const ls = layers(hostedCluster('a', {}, { isolation: 'SharedKernel' }), [nodePool('a', 'fast', { provider: 'pod' })], PROVIDERS, platform);
    expect(ls[0].text).toContain('Pool fast');
    expect(isolationSentence(ls, 'SharedKernel')).toBe("Some nodes share this cluster's kernel.");
  });

  it('tells that the local network is open when nothing more is blocked, and that there is no quota', () => {
    const ls = layers(hostedCluster('a', { isolation: { networkPolicies: true } }), [], PROVIDERS, platform);
    expect(ls.find(l => l.id === 'reach')!.title).toBe('The nodes reach your local network');
    expect(ls.find(l => l.id === 'quota')!.fix).toBeTruthy();
  });
});

describe('a quota', () => {
  it('is not missed where the nodes take nothing from this cluster', () => {
    const ids = (provider: string) => layers(hostedCluster('a', { isolation: {} }), [nodePool('a', 'w', { provider })], PROVIDERS, platform).map(l => l.id);
    expect([ids('vm').includes('quota'), ids('metal').includes('quota')]).toEqual([true, false]);
  });
});

describe('isolation in one sentence', () => {
  const say = (c = hostedCluster('a'), provider = 'vm') => {
    const pools = [nodePool('a', 'w', { provider })];
    return isolationSentence(layers(c, pools, PROVIDERS, platform), clusterLevel({ ...c, status: { ...c.status!, isolation: undefined } }, pools, PROVIDERS));
  };

  it('never hides that the local network is open', () => {
    expect(say()).toBe('The network between its nodes and this cluster is closed.');
    expect(say(hostedCluster('a', { isolation: {} }))).toBe('The network between its nodes and this cluster is closed. Your local network is open to them.');
  });

  it('never says closed for physical nodes: no policy here binds them', () => {
    expect(say(hostedCluster('a'), 'metal')).toBe('Its nodes stand on your own network: only its firewalls limit them.');
  });
});

describe('conditions', () => {
  it('come in the order things happen, unknown ones last; snapshots that are off are not missing', () => {
    const c = hostedCluster('a', { etcd: { replicas: 1 } }, { conditions: [cond('NewThing', 'True', 'From a newer operator.'), cond('EtcdReady', 'False', '0 of 1.')] });
    const rows = conditionRows(c, NOW);
    expect(rows.map(r => r.type)).not.toContain('BackupReady');
    expect(rows[rows.length - 1]).toMatchObject({ type: 'NewThing', title: 'New Thing' });
    expect(rows.find(r => r.type === 'EtcdReady')).toMatchObject({ tone: 'warn', state: 'No', tab: 'control-plane' });
    expect(rows.find(r => r.type === 'Ready')).toMatchObject({ tone: 'idle', state: 'Not reported yet' });
  });
});

describe('needs attention', () => {
  it('a quiet scene says nothing but the patch to install', () => {
    expect(keys({ clusters: [hostedCluster('a')], pools: [nodePool('a', 'w')], providers: PROVIDERS })).toEqual(['idle a/patch']);
  });

  it('says a degraded pool once, when the cluster names it already', () => {
    const pools = [nodePool('a', 'w', {}, { phase: 'Degraded' }), nodePool('a', 'x', {}, { phase: 'Degraded' })];
    const c = hostedCluster('a', {}, { phase: 'Degraded', message: 'One node of pool w is not ready.' });
    expect(keys({ clusters: [c], pools })).toEqual(['warn a/degraded', 'warn a/pool/x']);
  });

  it('puts broken things first', () => {
    const rank = ['err', 'warn', 'idle'];
    const tones = attention(input(fixtureLists())).map(a => rank.indexOf(a.tone));
    expect(tones).toEqual([...tones].sort());
    expect(attention(input(fixtureLists()))[0].title).toBe('sandbox is degraded');
  });

  it.each([
    ['an engine part', { config: { ...CONFIG, status: { ...CONFIG.status, engine: [{ name: 'kamaji', ready: false }] } } }, 'err engine'],
    ['the gateway', { gatewayDown: true }, 'warn gateway'],
    ['a failed snapshot', snapshot('Failed', '2026-12-17T11:00:00Z'), 'warn a/snapshot'],
    ['an old snapshot', snapshot('Succeeded', '2026-12-10T11:00:00Z'), 'warn a/snapshot'],
    ['a blocked pool', { clusters: [hostedCluster('a')], pools: [nodePool('a', 'w', {}, { phase: 'Blocked' as const })] }, 'err a/pool/w'],
    ['a claimed host that is offline', { hosts: [host('h', { phase: 'Offline', claimedBy: { cluster: 'a', pool: 'w', namespace: 'x', machine: 'm' } })] }, 'warn host/h'],
  ] as [string, Partial<AttentionInput>, string][])('%s', (_n, i, want) => expect(keys(i)).toContain(want));

  it('one line for the top bar', () => {
    expect(summarize([hostedCluster('a'), hostedCluster('b')], [])).toMatchObject({ tone: 'ok', text: 'Both clusters are ready' });
    expect(summarize([], [])).toMatchObject({ tone: 'idle', text: 'No hosted cluster' });
  });
});

describe('the verdict', () => {
  it.each([
    ['one', [hostedCluster('a')], 'a is ready.'],
    ['two', [hostedCluster('a'), hostedCluster('b')], 'Both clusters are ready.'],
    ['one that changes', [hostedCluster('a'), hostedCluster('b', {}, { phase: 'Upgrading' })], '1 of 2 clusters is ready. b is upgrading.'],
    ['one that is paused', [hostedCluster('a', {}, { phase: 'Paused' })], 'a is paused.'],
    ['one that is broken', [hostedCluster('a', {}, { phase: 'Degraded', message: 'etcd lost a member.' })], 'a is degraded: etcd lost a member.'],
  ])('%s', (_n, cs, want) => expect(verdict(cs)).toBe(want));
});
