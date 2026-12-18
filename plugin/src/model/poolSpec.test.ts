import {   asIntOrString,
  changeEffect,
  effectLines,
  freeName,
  intOrPercent,
machineAskRefusal,   newPool,
  nodeLabelProblem,
  poolCountWords,
  poolNameProblem,
  poolProblems,
  poolVersionProblem,
  poolVersionTargets,
  providerRefusal,
  rolloutWords,
  rotated,
  scaled,
  scaleRefusal,
  sshKeyProblem,
  taintProblem,
withMachineAsk,
  withPaused,
} from './poolSpec';
import { HostedCluster, NodePool, NodeProvider } from './types';

const cluster = (o: Partial<HostedCluster['spec']> = {}, version = 'v1.34.2'): HostedCluster => ({ metadata: { name: 'demo' }, spec: { kubernetesVersion: version, ...o }, status: { version } });
const provider = (o: Partial<NodeProvider['spec']> = {}, status: NodeProvider['status'] = { ready: true }): NodeProvider => ({
  metadata: { name: 'vm' },
  spec: { displayName: 'Virtual machines', type: 'BuiltIn', driver: 'vm', isolation: { level: 'VirtualMachine' }, parametersSchema: { type: 'object', properties: { cores: { type: 'integer', minimum: 1, default: 2 } } }, ...o },
  status,
});
const pool = (spec: Partial<NodePool['spec']> = {}): NodePool => {
  const p = newPool({ cluster: 'demo', provider: 'vm', name: 'workers', replicas: 3 });
  return { ...p, spec: { ...p.spec, ...spec } };
};
const fields = (p: NodePool, ctx = {}) => poolProblems(p, { cluster: cluster(), provider: provider(), ...ctx }).map(x => x.field);

describe('a new pool', () => {
  it('lives in the control-plane namespace and leaves out what is empty', () => {
    expect(newPool({ cluster: 'demo', provider: 'vm', name: 'workers', parameters: {} })).toEqual({
      apiVersion: 'cloister.magesgate.com/v1alpha1',
      kind: 'NodePool',
      metadata: { name: 'workers', namespace: 'cloister-demo' },
      spec: { clusterName: 'demo', provider: 'vm', replicas: 1 },
    });
    expect(fields(pool())).toEqual([]);
  });
  it('finds a free name', () => {
    expect(freeName('workers', [])).toBe('workers');
    expect(freeName('workers', ['workers', 'workers-2'])).toBe('workers-3');
  });
  it.each([['', /name/], ['2a', /letter/], ['Workers', /Lower/], ['a-', /Lower/], ['a'.repeat(41), /40/], ['taken', /has a pool/]])('refuses the name %s', (n, re) => expect(poolNameProblem(n, ['taken'])).toMatch(re));
});

describe('problems', () => {
  it.each<[string, Partial<NodePool['spec']>, string[]]>([
    ['too many nodes', { replicas: 501 }, ['replicas']],
    ['autoscaling min over max', { autoscaling: { min: 4, max: 2 } }, ['autoscaling.min']],
    ['autoscaling max 0', { autoscaling: { min: 0, max: 0 } }, ['autoscaling.max']],
    ['a parameter out of bounds', { parameters: { cores: 0 } }, ['parameters.cores']],
    ['an unknown parameter', { parameters: { nope: 1 } }, ['parameters.nope']],
    ['no way to replace a node', { rollout: { maxSurge: 0, maxUnavailable: '0%' } }, ['rollout.maxSurge']],
    ['a share that is not one', { rollout: { maxSurge: '25 percent' } }, ['rollout.maxSurge']],
    ['a hasty health check', { healthCheck: { unhealthyAfterSeconds: 5 } }, ['healthCheck.unhealthyAfterSeconds']],
    ['a reserved label', { labels: { 'node-role.kubernetes.io/worker': '' } }, ['labels']],
    ['a private key', { sshAuthorizedKeys: ['-----BEGIN OPENSSH PRIVATE KEY-----'] }, ['sshAuthorizedKeys']],
    ['a newer version', { kubernetesVersion: 'v1.35.0' }, ['kubernetesVersion']],
  ])('%s', (_n, spec, want) => expect(fields(pool(spec))).toEqual(want));
  it('asks for consent before a shared-kernel pool', () => {
    const p = provider({ isolation: { level: 'SharedKernel' } });
    expect(poolProblems(pool(), { cluster: cluster(), provider: p })[0].text).toMatch(/kernel/);
    expect(poolProblems(pool(), { cluster: cluster({ isolation: { allowSharedKernel: true } }), provider: p })).toEqual([]);
  });
});

describe('labels, taints, keys', () => {
  it.each<[string, string, boolean]>([
    ['team', 'web', true],
    ['example.com/team', '', true],
    ['node.kubernetes.io/instance-type', 'big', true],
    ['node.kubernetes.io/pool', 'x', true],
    ['node-restriction.kubernetes.io/x', 'y', false],
    ['kubernetes.io/role', 'x', false],
    ['bad key', 'x', false],
    ['a/b/c', 'x', false],
    ['team', 'not valid!', false],
  ])('label %s=%s: %s', (k, v, ok) => expect(nodeLabelProblem(k, v) === null).toBe(ok));
  it('finds a taint written twice', () => {
    const a = { key: 'gpu', effect: 'NoSchedule' as const };
    const b = { key: 'gpu', value: 'x', effect: 'NoSchedule' as const };
    expect(taintProblem(a, [a])).toBeNull();
    expect(taintProblem(b, [a, b])).toMatch(/twice/);
  });
  it.each([['ssh-ed25519 AAAAC3NzaC1lZDI1 me@x', true], ['ssh-rsa AAAA==', true], ['me@x', false]])('ssh key %s', (k, ok) => expect(sshKeyProblem(k) === null).toBe(ok));
});

describe('versions', () => {
  it.each<[string | undefined, boolean]>([[undefined, true], ['v1.34.2', true], ['v1.31.0', true], ['v1.30.9', false], ['v1.34.3', false], ['1.34.2', false]])('%s', (v, ok) => expect(poolVersionProblem(v, cluster()) === null).toBe(ok));
  it('offers what is newer than the nodes and not newer than the control plane', () => {
    const p = { ...pool({ kubernetesVersion: 'v1.33.1' }), status: { version: 'v1.33.1' } };
    expect(poolVersionTargets(p, cluster(), ['v1.35.0', 'v1.34.2', 'v1.34.0', 'v1.33.5', 'v1.33.1'])).toEqual(['v1.34.2', 'v1.34.0', 'v1.33.5']);
  });
});

describe('what a change does', () => {
  const s = pool({ labels: { a: '1' } }).spec;
  it.each<[string, Partial<NodePool['spec']>, boolean, number]>([
    ['more nodes', { replicas: 5 }, false, 2],
    ['fewer nodes', { replicas: 1 }, false, -2],
    ['rollout', { rollout: { maxSurge: 2 } }, false, 0],
    ['pause', { paused: true }, false, 0],
    ['labels', { labels: { a: '2' } }, true, 0],
    ['an empty list is no change', { taints: [], labels: { a: '1' } }, false, 0],
    ['parameters', { parameters: { cores: 4 } }, true, 0],
  ])('%s', (_n, change, replaces, nodes) => {
    const e = changeEffect(s, { ...s, ...change });
    expect([e.replaces, e.nodes]).toEqual([replaces, nodes]);
  });
  it('says it in words', () => {
    expect(effectLines(pool(), pool({ replicas: 2 }))[0]).toMatch(/1 node is drained and deleted/);
    expect(effectLines(pool(), pool({ parameters: { cores: 4 } }))[0]).toMatch(/Every node is replaced, because the node settings changed/);
    expect(effectLines(pool(), pool({ healthCheck: { enabled: false } }))).toEqual(['No node is touched.']);
    expect(effectLines(pool(), pool({ replicas: 4, paused: true })).pop()).toMatch(/paused/);
  });
  it('explains a rollout', () => {
    expect(rolloutWords(undefined, 3)).toMatch(/1 new node at a time joins before an old one leaves.*10 minutes/);
    expect(rolloutWords({ maxSurge: 0, maxUnavailable: 1, drainTimeoutSeconds: 0 }, 3)).toMatch(/leaves before a new one joins.*however long/);
    expect(rolloutWords({ maxSurge: '50%', maxUnavailable: 1 }, 4)).toMatch(/2 nodes more and 1 node fewer/);
  });
  it('reads counts and shares', () => {
    expect([intOrPercent('25%', 3, true), intOrPercent('25%', 3, false), intOrPercent(2, 3, true), intOrPercent('2', 3, true), intOrPercent('x', 3, true)]).toEqual([1, 0, 2, 2, null]);
    expect([asIntOrString('2'), asIntOrString('25%'), asIntOrString('')]).toEqual([2, '25%', undefined]);
  });
});

describe('buttons', () => {
  it('scales within bounds, and not over the autoscaler or a pause', () => {
    expect(scaled(pool(), -1).spec.replicas).toBe(0);
    expect(scaleRefusal(pool())).toBeNull();
    expect(scaleRefusal(pool({ autoscaling: { min: 1, max: 3 } }))).toMatch(/autoscaler/);
    expect(scaleRefusal(pool({ paused: true }))).toMatch(/paused/);
  });
  it('pauses, resumes and rotates without other changes', () => {
    expect(withPaused(withPaused(pool(), true), false)).toEqual(pool());
    expect(rotated(pool(), 0).metadata.annotations).toEqual({ 'cloister.magesgate.com/rotate-now': '1970-01-01T00:00:00.000Z' });
  });
  it('counts in words', () => {
    expect(poolCountWords({ ...pool(), status: { readyReplicas: 2 } })).toBe('2 of 3 nodes ready');
    expect(poolCountWords({ ...pool(), status: { readyReplicas: 3 } })).toBe('3 of 3 nodes ready');
    expect(poolCountWords(pool({ replicas: 0 }))).toBe('No nodes');
  });
});

describe('where a pool may run', () => {
  const aws = provider({ type: 'ClusterAPI', driver: undefined, displayName: 'AWS', isolation: { level: 'External' } });
  it.each<[string, NodeProvider, HostedCluster | null, RegExp | null]>([
    ['ready', provider(), cluster(), null],
    ['turned off', provider({ enabled: false }), cluster(), /turned off/],
    ['something is missing', provider({}, { ready: false, missing: ['VirtualMachine.kubevirt.io'] }), null, /VirtualMachine\.kubevirt\.io/],
    ['an external provider in a cluster of ours', aws, cluster(), /own the whole cluster/],
    ['ours in an external cluster', provider(), cluster({ infrastructureProvider: 'aws' }), /runs on aws/],
    ['metal behind Passthrough', provider({ driver: 'metal' }), cluster({ endpoint: { type: 'Passthrough' } }), /Passthrough/],
  ])('%s', (_n, p, c, re) => {
    const r = providerRefusal(p, c);
    if (re) expect(r).toMatch(re);
    else expect(r).toBeNull();
  });
});

describe('one machine', () => {
  const p = newPool({ cluster: 'demo', provider: 'vm', name: 'workers', replicas: 3 });
  it('is asked for with an annotation, one at a time', () => {
    const asked = withMachineAsk(p, 'replace', 'demo-workers-abc');
    expect(asked.metadata.annotations).toEqual({ 'cloister.magesgate.com/replace-machine': 'demo-workers-abc' });
    expect(machineAskRefusal(p, 'replace')).toBeNull();
    expect(machineAskRefusal(asked, 'remove')).toMatch(/still acting on demo-workers-abc/);
  });
  it('cannot be removed under the autoscaler, but can be replaced', () => {
    const auto = { ...p, spec: { ...p.spec, autoscaling: { min: 1, max: 4 } } };
    expect(machineAskRefusal(auto, 'remove')).toMatch(/autoscaler/);
    expect(machineAskRefusal(auto, 'replace')).toBeNull();
    expect(machineAskRefusal({ ...p, spec: { ...p.spec, paused: true } }, 'replace')).toMatch(/paused/);
  });
});
