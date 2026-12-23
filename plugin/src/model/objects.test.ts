// Kubernetes objects as rows: pods, workloads, Services, events, machines, snapshots, certificates, access, capacity, logs.

import { accessRows, subjectProblem, withAccess } from './access';
import { belongsTo } from './belongs';
import { allocatable, cores, podRequests, shares } from './capacity';
import { certificateRows } from './certificates';
import { clusterPod, hostedCluster, machine, managementNode, NOW } from './fixtures';
import { filterLines, parseLogLine } from './logs';
import { lifeSteps, liveNode, machineWord } from './machines';
import { nodesNamespace } from './names';
import { snapshotPlan, snapshotRuns } from './snapshots';
import { LABELS, MachineStatus, Obj } from './types';
import { eventRows, matches, ownWorkloads, podsSentence, podState, serviceAddresses, usesOf, workloadRow } from './workloads';

const pod = (status: any, spec: any = { containers: [{ name: 'a' }] }, meta: any = {}): Obj => ({ metadata: { name: 'p', namespace: 'n', ...meta }, spec, status });

describe('pods', () => {
  it.each([
    ['running', pod({ phase: 'Running', containerStatuses: [{ ready: true }] }), 'ok', 'Running'],
    ['half ready', pod({ phase: 'Running', containerStatuses: [{ ready: true }, { ready: false }] }, { containers: [{}, {}] }), 'warn', '1 of 2 containers ready'],
    ['crashing', pod({ phase: 'Running', containerStatuses: [{ ready: false, state: { waiting: { reason: 'CrashLoopBackOff' } } }] }), 'err', 'Keeps crashing'],
    ['no image', pod({ phase: 'Pending', containerStatuses: [{ state: { waiting: { reason: 'ImagePullBackOff' } } }] }), 'err', 'Cannot get its image'],
    ['no room', pod({ phase: 'Pending', conditions: [{ type: 'PodScheduled', status: 'False', message: 'Insufficient memory' }] }), 'warn', 'No node has room for it'],
    ['done', pod({ phase: 'Succeeded' }), 'idle', 'Done'],
    ['evicted', pod({ phase: 'Failed', reason: 'Evicted' }), 'err', 'Evicted'],
    ['stopping', pod({ phase: 'Running' }, undefined, { deletionTimestamp: 'x' }), 'idle', 'Stopping'],
    ['an unknown reason', pod({ phase: 'Pending', containerStatuses: [{ state: { waiting: { reason: 'SomethingNew' } } }] }), 'warn', 'Something new'],
  ])('%s', (_n, p, tone, word) => expect(podState(p)).toMatchObject({ tone, word }));

  it('counts restarts of every container, also the init ones', () => {
    const s = podState(pod({ phase: 'Running', containerStatuses: [{ ready: true, restartCount: 2, lastState: { terminated: { finishedAt: '2026-12-17T10:00:00Z' } } }], initContainerStatuses: [{ restartCount: 1 }] }));
    expect([s.restarts, s.lastRestart]).toEqual([3, Date.parse('2026-12-17T10:00:00Z')]);
  });

  it('a sentence for many, the worst first', () => {
    const up = pod({ phase: 'Running', containerStatuses: [{ ready: true }] });
    expect(podsSentence([up, pod({ phase: 'Failed' }), up])).toBe('1 failed and 2 running');
  });
});

describe('workloads and Services', () => {
  it('a workload scaled to zero is not broken; a run of a CronJob is not a row', () => {
    const dep = { kind: 'Deployment', metadata: { name: 'd', namespace: 'n' }, spec: { replicas: 0 } };
    expect(workloadRow(dep)).toMatchObject({ tone: 'idle', state: 'Scaled to zero' });
    const job = (own: boolean): Obj => ({ kind: 'Job', metadata: { name: 'j', ownerReferences: own ? [{ kind: 'CronJob', name: 'c' }] : [] } });
    expect(ownWorkloads([dep, job(true), job(false)])).toHaveLength(2);
  });

  it('a Service says where it is reached', () => {
    const svc = (spec: any, status = {}) => serviceAddresses({ metadata: { name: 's' }, spec, status });
    expect(svc({ type: 'NodePort', clusterIP: '10.1.0.1', ports: [{ port: 80, nodePort: 30080 }] })).toEqual({ inside: '10.1.0.1:80', outside: ['any node, port 30080'] });
    expect(svc({ type: 'LoadBalancer', clusterIP: '10.1.0.1', ports: [{ port: 80, nodePort: 1 }] }, { loadBalancer: { ingress: [{ ip: '192.0.2.5' }] } }).outside).toEqual(['192.0.2.5:80']);
    expect(svc({ clusterIP: 'None', ports: [{ port: 80 }] })).toEqual({ inside: 'Headless', outside: [] });
  });

  it('events of both APIs, the newest first', () => {
    const rows = eventRows([
      { metadata: { name: 'a' }, lastTimestamp: '2026-12-17T10:00:00Z', type: 'Normal', count: 4, involvedObject: { kind: 'Pod', name: 'x' } } as any,
      { metadata: { name: 'b' }, eventTime: '2026-12-17T11:00:00Z', type: 'Warning', note: 'late', regarding: { kind: 'Node', name: 'y' } } as any,
    ]);
    expect(rows.map(r => [r.object.name, r.warning, r.count])).toEqual([
      ['y', true, 1],
      ['x', false, 4],
    ]);
  });

  it('every word must match', () => {
    expect(matches('web shop', 'shop', 'web-1')).toBe(true);
    expect(matches('web other', 'shop', 'web-1')).toBe(false);
    expect(matches('  ', 'x')).toBe(true);
  });
});

describe('machines', () => {
  it.each([
    ['waiting', { phase: 'Pending', ready: false, nodeName: '' }, ['done', 'now', 'todo', 'todo']],
    ['made, joining', { phase: 'Provisioned', ready: false, nodeName: '', workload: 'Pod/n/a' }, ['done', 'done', 'now', 'todo']],
    ['ready', { workload: 'Pod/n/a' }, ['done', 'done', 'done', 'done']],
    ['node not ready', { ready: false, workload: 'Pod/n/a' }, ['done', 'done', 'done', 'failed']],
    ['failed while being made', { phase: 'Failed', ready: false, nodeName: '' }, ['done', 'failed', 'todo', 'todo']],
    ['leaving', { phase: 'Deleting', workload: 'Pod/n/a' }, ['done', 'done', 'done', 'done', 'now']],
  ] as [string, Partial<MachineStatus>, string[]][])('life: %s', (_n, over, want) => expect(lifeSteps(machine('a', over)).map(s => s.state)).toEqual(want));

  it('the live node can say more than the machine', () => {
    const node = (conds: any[], spec = {}): Obj => ({ metadata: { name: 'a' }, spec, status: { conditions: [{ type: 'Ready', status: 'True' }, ...conds], allocatable: { cpu: '1900m', memory: '1Gi', pods: '110' } } });
    expect(machineWord(machine('a'), node([{ type: 'DiskPressure', status: 'True' }]))).toEqual({ tone: 'warn', word: 'It runs out of disk' });
    expect(machineWord(machine('a'), node([], { unschedulable: true })).word).toBe('Ready, takes no new pods');
    expect(machineWord(machine('a', { upToDate: false })).word).toBe('Ready, will be replaced');
    expect(liveNode(node([]))).toMatchObject({ cpu: expect.closeTo(1.9), memory: 2 ** 30, pods: 110, ready: true });
  });
});

describe('snapshots and certificates', () => {
  const job = (name: string, status: any, meta: any = {}): Obj => ({ metadata: { name, labels: { [LABELS.role]: 'etcd-snapshot' }, ...meta }, status });

  it('runs, with who asked and how it went', () => {
    const runs = snapshotRuns([
      job('old', { startTime: '2026-12-17T00:00:00Z', completionTime: '2026-12-17T00:00:30Z', conditions: [{ type: 'Complete', status: 'True' }] }, { ownerReferences: [{ kind: 'CronJob', name: 'x' }] }),
      job('new', { startTime: '2026-12-17T06:00:00Z', conditions: [{ type: 'Failed', status: 'True', message: 'No space left', lastTransitionTime: '2026-12-17T06:01:00Z' }] }),
      job('a-restore-tq7vja-save', { startTime: '2026-12-17T07:00:00Z', completionTime: '2026-12-17T07:00:05Z', conditions: [{ type: 'Complete', status: 'True' }] }),
      { metadata: { name: 'something-else' } },
    ]);
    expect(runs.map(r => [r.name, r.state.word, r.by, r.tookMs])).toEqual([
      ['a-restore-tq7vja-save', 'Saved', 'restore', 5_000],
      ['new', 'Failed', 'person', 60_000],
      ['old', 'Saved', 'plan', 30_000],
    ]);
  });

  it('the plan is in UTC; a paused cluster has no next run', () => {
    expect(new Date(snapshotPlan(hostedCluster('a'), NOW)!.next[0]).toISOString()).toBe('2026-12-17T18:00:00.000Z');
    const snapshots = { enabled: true, schedule: '0 1 * * *' };
    expect(snapshotPlan(hostedCluster('a', { paused: true, etcd: { snapshots } }), NOW)!.next).toEqual([]);
    expect(snapshotPlan(hostedCluster('a', { etcd: {} }), NOW)).toBeNull();
  });

  it('a certificate that is not renewed in time is told', () => {
    const at = (days: number) => new Date(NOW + days * 86_400_000).toISOString();
    const rows = certificateRows([{ name: 'apiserver', notAfter: at(200) }, { name: 'etcd-ca', notAfter: at(5) }, { name: 'x', notAfter: at(-1) }], NOW);
    expect(rows.map(r => `${r.title}: ${r.word}`)).toEqual(['API server: Valid', "etcd's authority: Ends soon", 'x: Expired']);
  });
});

describe('access', () => {
  const anna = { kind: 'User' as const, name: 'anna' };

  it('moves a person between the lists and leaves no empty list', () => {
    const c = withAccess(hostedCluster('a'), anna, 'viewers');
    expect(accessRows(c)).toEqual([{ subject: anna, level: 'viewers' }]);
    const up = withAccess(c, anna, 'admins');
    expect(up.spec.access).toEqual({ admins: [anna] });
    expect(withAccess(up, anna, null).spec.access).toBeUndefined();
  });

  it("leaves the cluster in Headlamp's list when a person comes or goes", () => {
    const listed = hostedCluster('a', { access: { listInHeadlamp: true } });
    const c = withAccess(listed, anna, 'viewers');
    expect(c.spec.access).toEqual({ listInHeadlamp: true, viewers: [anna] });
    expect(withAccess(c, anna, null).spec.access).toEqual({ listInHeadlamp: true });
  });

  it('refuses what would be wrong', () => {
    expect(subjectProblem({ kind: 'ServiceAccount', name: 'x' }, [])).toContain('namespace');
    expect(subjectProblem({ kind: 'Group', name: 'system:unauthenticated' }, [])).toContain('without signing in');
    expect(subjectProblem(anna, [{ subject: anna, level: 'admins' }])).toContain('already');
  });
});

describe('what the clusters take here', () => {
  it('adds requests: the larger of init and main containers, and the overhead', () => {
    const r = (cpu: string, memory: string) => ({ resources: { requests: { cpu, memory } } });
    const p = pod({}, { containers: [r('100m', '1Gi'), r('200m', '1Gi')], initContainers: [r('1', '128Mi')], overhead: { cpu: '0', memory: '1Gi' } });
    expect(podRequests(p)).toEqual({ cpu: 1, memory: 3 * 2 ** 30 });
  });

  it('by cluster, control plane apart from nodes; finished pods hold nothing', () => {
    const done = clusterPod('a', 'done', 'etcd-snapshot', { cpu: '8' });
    done.status.phase = 'Succeeded';
    const s = shares([clusterPod('a', 'cp', 'control-plane', { cpu: '1' }), clusterPod('a', 'n', 'node', { cpu: '2', namespace: nodesNamespace('a') }), done, clusterPod('b', 'x', 'etcd', { cpu: '1', memory: '8Gi' })]);
    expect(s.map(x => [x.cluster, x.controlPlane.cpu, x.nodes.cpu])).toEqual([
      ['b', 1, 0],
      ['a', 1, 2],
    ]);
    expect(allocatable([managementNode('n'), managementNode('m')]).cpu).toBe(32);
    expect([0, 0.001, 0.25, 12.4].map(cores)).toEqual(['0', 'under 0.01', '0.25', '12']);
  });

  it('use from metrics', () => {
    const usage = { cpu: '250m', memory: '1Mi' };
    expect(usesOf([{ metadata: { name: 'p', namespace: 'n' }, containers: [{ usage }, { usage }] } as any]).get('n/p')).toEqual({ cpu: 0.5, memory: 2 ** 21 });
  });
});

describe('which cluster an object belongs to', () => {
  it.each([
    ['a node pod', { kind: 'Pod', metadata: { name: 'x', labels: { [LABELS.cluster]: 'demo', [LABELS.role]: 'node' } } }, 'demo'],
    ['its namespace', { kind: 'Namespace', metadata: { name: 'cloister-demo', labels: { [LABELS.managedBy]: 'cloister' } } }, 'demo'],
    ["somebody's own namespace with a like name", { kind: 'Namespace', metadata: { name: 'cloister-docs' } }, undefined],
    ['another pod', { kind: 'Pod', metadata: { name: 'x' } }, undefined],
  ] as [string, Obj, string | undefined][])('%s', (_n, o, want) => expect(belongsTo(o)?.cluster).toBe(want));
});

describe('log lines', () => {
  it.each([
    ['E1217 10:00:00.123456       1 server.go:12] it broke', 'error'],
    ['I1217 10:00:00.123456       1 server.go:12] fine', 'info'],
    ['{"level":"warn","ts":"2026-12-17T10:00:00Z","msg":"slow"}', 'warn'],
  ])('%s', (raw, level) => expect(parseLogLine(raw).level).toBe(level));

  it('a JSON line shows its message and the fields that are left', () => {
    expect(parseLogLine('{"level":"info","ts":"x","caller":"a.go:1","msg":"took long","took":"2s"}').msg).toBe('took long  took=2s');
  });

  it('filters by level and words', () => {
    const lines = ['E1217 10:00:00.1 1 a.go:1] broke', 'I1217 10:00:00.1 1 a.go:1] fine'].map(parseLogLine);
    expect(filterLines(lines, 'error', '')).toHaveLength(1);
    expect(filterLines(lines, 'debug', 'fine')).toHaveLength(1);
  });
});
