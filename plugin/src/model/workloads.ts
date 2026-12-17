/*
 * Kubernetes objects as rows for people: pods, what runs them, Services,
 * namespaces and events. The same for the hosted cluster's own objects and
 * for the pods that make its control plane here.
 */

import { count, listWords, ms, parseQuantity, upperFirst } from './format';
import { PhaseWord, Tone } from './phase';
import { Obj } from './types';

/** "CrashLoopBackOff" as "Crash loop back off". */
const words = (reason: string) => upperFirst(reason.replace(/([a-z])([A-Z])/g, '$1 $2').toLowerCase());

const WAITING: Record<string, PhaseWord> = {
  CrashLoopBackOff: { tone: 'err', word: 'Keeps crashing' },
  ImagePullBackOff: { tone: 'err', word: 'Cannot get its image' },
  ErrImagePull: { tone: 'err', word: 'Cannot get its image' },
  InvalidImageName: { tone: 'err', word: 'Its image name is wrong' },
  CreateContainerConfigError: { tone: 'err', word: 'Its settings are missing' },
  CreateContainerError: { tone: 'err', word: 'Cannot be made' },
  ContainerCreating: { tone: 'move', word: 'Being made' },
  PodInitializing: { tone: 'move', word: 'Preparing' },
};

export interface PodState extends PhaseWord {
  ready: number;
  containers: number;
  restarts: number;
  lastRestart: number | null;
  message?: string;
}

export function podState(p: Obj): PodState {
  const cs = (p.status?.containerStatuses ?? []) as any[];
  const inits = (p.status?.initContainerStatuses ?? []) as any[];
  const total = p.spec?.containers?.length ?? cs.length;
  const ready = cs.filter(c => c.ready).length;
  const all = [...inits, ...cs];
  const restarts = all.reduce((n, c) => n + (c.restartCount ?? 0), 0);
  const lastRestart = all.reduce<number | null>((at, c) => {
    const end = ms(c.lastState?.terminated?.finishedAt);
    return end !== null && (at === null || end > at) ? end : at;
  }, null);
  const base = { ready, containers: total, restarts, lastRestart };
  const say = (tone: Tone, word: string, message?: string): PodState => ({ ...base, tone, word, message });
  if (p.metadata.deletionTimestamp) return say('idle', 'Stopping');
  const phase = p.status?.phase;
  if (phase === 'Succeeded') return say('idle', 'Done');
  if (phase === 'Failed') return say('err', p.status?.reason ? words(p.status.reason) : 'Failed', p.status?.message);
  const waiting = all.map(c => c.state?.waiting).find(w => w?.reason && WAITING[w.reason]?.tone !== 'move') ?? all.map(c => c.state?.waiting).find(Boolean);
  if (waiting?.reason) {
    const w = WAITING[waiting.reason] ?? { tone: 'warn' as const, word: words(waiting.reason) };
    return say(w.tone, w.word, waiting.message);
  }
  if (phase === 'Pending') {
    const sched = (p.status?.conditions ?? []).find((c: any) => c.type === 'PodScheduled' && c.status === 'False');
    return sched ? say('warn', 'No node has room for it', sched.message) : say('move', 'Starting');
  }
  if (phase === 'Running') return ready === total ? say('ok', 'Running') : say('warn', `${ready} of ${count(total, 'container')} ready`);
  return say('idle', phase ? words(phase) : 'Unknown');
}

export interface WorkloadRow {
  key: string;
  kind: string;
  namespace: string;
  name: string;
  tone: Tone;
  state: string;
  images: string[];
  createdAt?: string;
  obj: Obj;
}

export const WORKLOAD_PATHS: Record<string, string> = {
  Deployment: '/apis/apps/v1/deployments',
  StatefulSet: '/apis/apps/v1/statefulsets',
  DaemonSet: '/apis/apps/v1/daemonsets',
  Job: '/apis/batch/v1/jobs',
  CronJob: '/apis/batch/v1/cronjobs',
};

function workloadState(o: Obj): [Tone, string] {
  const s = o.status ?? {};
  const of = (ready = 0, wanted = 0): [Tone, string] => (wanted === 0 ? ['idle', 'Scaled to zero'] : [ready >= wanted ? 'ok' : ready ? 'warn' : 'err', `${ready} of ${wanted} ready`]);
  switch (o.kind) {
    case 'Deployment':
    case 'StatefulSet':
      return of(s.readyReplicas, o.spec?.replicas ?? 1);
    case 'DaemonSet':
      return s.desiredNumberScheduled ? of(s.numberReady, s.desiredNumberScheduled) : ['idle', 'No node wants it'];
    case 'Job': {
      if ((s.conditions ?? []).some((c: any) => c.type === 'Failed' && c.status === 'True')) return ['err', 'Failed'];
      if ((s.conditions ?? []).some((c: any) => c.type === 'Complete' && c.status === 'True')) return ['ok', 'Done'];
      return s.active ? ['move', 'Running'] : ['idle', 'Waiting'];
    }
    case 'CronJob':
      return o.spec?.suspend ? ['idle', 'Paused'] : s.active?.length ? ['move', 'Running now'] : ['ok', `Runs at ${o.spec?.schedule}`];
    default:
      return ['idle', ''];
  }
}

export function workloadRow(o: Obj): WorkloadRow {
  const [tone, state] = workloadState(o);
  const tpl = o.kind === 'CronJob' ? o.spec?.jobTemplate?.spec?.template : o.spec?.template;
  return {
    key: `${o.kind}/${o.metadata.namespace}/${o.metadata.name}`,
    kind: o.kind ?? '',
    namespace: o.metadata.namespace ?? '',
    name: o.metadata.name,
    tone,
    state,
    images: (tpl?.spec?.containers ?? []).map((c: any) => c.image).filter(Boolean),
    createdAt: o.metadata.creationTimestamp,
    obj: o,
  };
}

/** Jobs that a CronJob started are its runs: the CronJob's row stands for them. */
export const ownWorkloads = (list: Obj[]) => list.filter(o => !(o.kind === 'Job' && o.metadata.ownerReferences?.some(r => r.kind === 'CronJob')));

/** Where a Service is reached: its own address, the ports opened on nodes, the outside addresses. */
export function serviceAddresses(s: Obj): { inside: string; outside: string[] } {
  const ports = (s.spec?.ports ?? []) as any[];
  const ip = s.spec?.type === 'ExternalName' ? s.spec.externalName : s.spec?.clusterIP === 'None' ? 'Headless' : s.spec?.clusterIP ?? '';
  const inside = ports.length && ip !== 'Headless' ? `${ip}:${ports.map(p => p.port).join(', ')}` : ip;
  const lb = ((s.status?.loadBalancer?.ingress ?? []) as any[]).map(i => i.ip ?? i.hostname).filter(Boolean);
  const outside = [
    ...lb.flatMap(a => ports.map(p => `${a}:${p.port}`)),
    ...(s.spec?.externalIPs ?? []).flatMap((a: string) => ports.map(p => `${a}:${p.port}`)),
    ...(!lb.length ? ports.filter(p => p.nodePort).map(p => `any node, port ${p.nodePort}`) : []),
  ];
  return { inside, outside };
}

export interface EventRow {
  key: string;
  at: number | null;
  warning: boolean;
  reason: string;
  object: { kind: string; name: string; namespace?: string };
  message: string;
  count: number;
  from: string;
}

/** Events, the newest first. Both APIs' fields: an event of events.k8s.io has no lastTimestamp. */
export function eventRows(events: Obj[]): EventRow[] {
  return events
    .map((e: any): EventRow => ({
      key: e.metadata.uid ?? `${e.metadata.namespace}/${e.metadata.name}`,
      at: ms(e.series?.lastObservedTime ?? e.lastTimestamp ?? e.eventTime ?? e.metadata.creationTimestamp),
      warning: e.type === 'Warning',
      reason: e.reason ?? '',
      object: { kind: (e.involvedObject ?? e.regarding)?.kind ?? '', name: (e.involvedObject ?? e.regarding)?.name ?? '', namespace: (e.involvedObject ?? e.regarding)?.namespace },
      message: e.message ?? e.note ?? '',
      count: e.series?.count ?? e.count ?? 1,
      from: e.source?.component ?? e.reportingComponent ?? '',
    }))
    .sort((a, b) => (b.at ?? 0) - (a.at ?? 0));
}

/** Every word of the search is somewhere in the row's texts. */
export function matches(q: string, ...texts: (string | undefined | null)[]): boolean {
  const hay = texts.filter(Boolean).join(' ').toLowerCase();
  return q.toLowerCase().split(/\s+/).filter(Boolean).every(w => hay.includes(w));
}

export interface Use {
  cpu: number;
  memory: number;
}

/** What each pod uses now, by "<namespace>/<name>" (metrics.k8s.io). */
export function usesOf(metrics: Obj[]): Map<string, Use> {
  return new Map(
    metrics.map((m: any) => [
      `${m.metadata.namespace}/${m.metadata.name}`,
      (m.containers ?? []).reduce((s: Use, c: any) => ({ cpu: s.cpu + (parseQuantity(c.usage?.cpu) ?? 0), memory: s.memory + (parseQuantity(c.usage?.memory) ?? 0) }), { cpu: 0, memory: 0 }),
    ])
  );
}

/** "3 running, 1 starting": how many pods are in each state, the worst first. */
export function podsSentence(pods: Obj[]): string {
  const rank: Tone[] = ['err', 'warn', 'move', 'ok', 'idle'];
  const by = new Map<string, { tone: Tone; n: number }>();
  for (const p of pods) {
    const s = podState(p);
    const w = s.word.toLowerCase();
    by.set(w, { tone: s.tone, n: (by.get(w)?.n ?? 0) + 1 });
  }
  return listWords([...by.entries()].sort((a, b) => rank.indexOf(a[1].tone) - rank.indexOf(b[1].tone)).map(([w, x]) => `${x.n} ${w}`));
}
