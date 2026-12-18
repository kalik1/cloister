/*
 * Activity: every operation started from Cloister (a cluster created, a
 * pool scaled, a host approved...) as a task with its outcome, newest
 * first. The API call may succeed
 * long before the outcome: a task can carry `until`, a condition on the
 * live objects that src/api/tasks.ts checks every few seconds, with a
 * timeout that turns the task into "check it yourself" instead of
 * spinning forever.
 *
 * `until` is generic on purpose (any kind: by phase, by a field's value,
 * gone or present), so a new flow adds nothing here. A change of an object
 * that is Ready already waits for `generation`: the phase counts only once
 * the operator has seen that version of the object.
 *
 * Kept per cluster in localStorage (the last 200).
 */

import { plain } from './plain';
import { Obj } from './types';

export type TaskStatus = 'running' | 'done' | 'failed' | 'warning';

export interface TaskTarget {
  /** A Kubernetes kind ("HostedCluster", "NodePool", "Host"). */
  kind: string;
  namespace?: string;
  name: string;
}

export type Until =
  /** The object reaches a phase: one of `done` (success), `warn` (finished with problems) or `failed`. */
  | {
      type: 'phase';
      kind: string;
      namespace?: string;
      name: string;
      done: string[];
      warn?: string[];
      failed: string[];
      /** The phase counts only when status.observedGeneration reached it. */
      generation?: number;
      /** How long the object may be missing before the task fails (the server deleted it, or it never came). */
      missingMs?: number;
    }
  /** The object is gone. */
  | { type: 'gone'; kind: string; namespace?: string; name: string }
  /** The object exists. */
  | { type: 'exists'; kind: string; namespace?: string; name: string }
  /** A field (a dotted path, "status.version") holds a value; `failed`: phases that end the wait. */
  | { type: 'field'; kind: string; namespace?: string; name: string; path: string; value: unknown; failed?: string[] }
  /**
   * A run that an annotation asks for, with its record {result, message} in the status. `before`: the record's time
   * when it was asked, so that an older run does not count. The annotation gone without a new record: it was refused.
   */
  | { type: 'run'; kind: string; namespace?: string; name: string; path: string; stamp: string; before?: string; annotation?: string };

export interface Task {
  id: string;
  /** What was asked, with its verb: "Upgrade demo to v1.34.2". */
  title: string;
  target?: TaskTarget;
  /** The API call, for the record ("create HostedCluster demo"). */
  detail?: string;
  status: TaskStatus;
  started: number;
  finished?: number;
  /** The API server's or the operator's answer, or the progress in words. */
  message?: string;
  /** 0..100 when known. */
  progress?: number;
  until?: Until;
  /** Give up waiting after this many ms (then: warning). */
  timeoutMs?: number;
}

type Listener = () => void;

const MAX = 200;
export const DEFAULT_TIMEOUT = 30 * 60 * 1000;

export class TaskStore {
  private tasks: Task[] = [];
  private listeners = new Set<Listener>();
  private storageKey = '';

  constructor(private storage: Pick<Storage, 'getItem' | 'setItem'> | null = safeStorage()) {}

  /** Switches to the task list of a cluster. */
  useCluster(cluster: string) {
    const k = `cloister.tasks.${cluster}`;
    if (k === this.storageKey) return;
    this.storageKey = k;
    try {
      const raw = this.storage?.getItem(k);
      // A task with nothing to wait for that was still running when the page
      // closed will never finish here: say so instead of spinning forever.
      this.tasks = (raw ? (JSON.parse(raw) as Task[]) : []).map(t =>
        t.status === 'running' && !t.until
          ? { ...t, status: 'warning' as const, finished: Date.now(), message: 'Interrupted: the page closed before the answer came. Check the target.' }
          : t
      );
    } catch {
      this.tasks = [];
    }
    this.emit();
  }

  subscribe = (l: Listener) => {
    this.listeners.add(l);
    return () => {
      this.listeners.delete(l);
    };
  };

  getSnapshot = (): Task[] => this.tasks;

  add(t: Omit<Task, 'id' | 'started' | 'status'> & Partial<Pick<Task, 'status' | 'started'>>): Task {
    const task: Task = {
      id: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`,
      started: Date.now(),
      status: 'running',
      timeoutMs: DEFAULT_TIMEOUT,
      ...t,
    };
    this.tasks = [task, ...this.tasks].slice(0, MAX);
    this.save();
    return task;
  }

  update(id: string, patch: Partial<Task>) {
    let changed = false;
    this.tasks = this.tasks.map(t => {
      if (t.id !== id) return t;
      const next = { ...t, ...patch };
      if (next.status !== 'running' && !next.finished) next.finished = Date.now();
      if (JSON.stringify(next) === JSON.stringify(t)) return t;
      changed = true;
      return next;
    });
    if (changed) this.save();
  }

  clearFinished() {
    this.tasks = this.tasks.filter(t => t.status === 'running');
    this.save();
  }

  running(): Task[] {
    return this.tasks.filter(t => t.status === 'running');
  }

  private save() {
    try {
      this.storage?.setItem(this.storageKey, JSON.stringify(this.tasks));
    } catch {
      /* private mode or full storage: tasks stay in memory */
    }
    this.emit();
  }

  private emit() {
    for (const l of this.listeners) l();
  }
}

function safeStorage(): Pick<Storage, 'getItem' | 'setItem'> | null {
  try {
    return typeof window !== 'undefined' ? window.localStorage : null;
  } catch {
    return null;
  }
}

export const tasks = new TaskStore();

/** The live objects, as `until` sees them: undefined while that kind is not loaded (or not readable), null when absent. */
export type Lookup = (kind: string, namespace: string | undefined, name: string) => Obj | null | undefined;

export type UntilResult = { status: TaskStatus; message?: string; progress?: number } | null;

/** A phase in words: "PowerOff" to "Power off". */
export function phaseWords(ph: string): string {
  return ph.replace(/([a-z])([A-Z])/g, (_m, a: string, b: string) => `${a} ${b.toLowerCase()}`);
}

/** What an object's status says about itself: its message, else the first condition that is False. */
export function statusReason(o: Obj | null | undefined): string | undefined {
  const s = o?.status ?? {};
  if (typeof s.message === 'string' && s.message) return plain(s.message);
  const bad = (s.conditions ?? []).find((c: { status?: string; message?: string }) => c.status === 'False' && c.message);
  return plain(bad?.message);
}

/** Progress 0..100 when the status says: a host's installation, a boot media's download. */
export function progressOf(o: Obj | null | undefined): number | undefined {
  const s = o?.status ?? {};
  const p = s.progress ?? s.downloadProgress;
  return typeof p === 'number' ? Math.max(0, Math.min(100, p)) : undefined;
}

const at = (o: unknown, path: string): unknown => path.split('.').reduce<any>((n, k) => (n === null || n === undefined ? undefined : n[k]), o);

/** Checks a task's `until` against the live objects; null: no news. `elapsedMs` since the task started. */
export function checkUntil(u: Until, get: Lookup, elapsedMs: number): UntilResult {
  const o = get(u.kind, u.namespace, u.name);
  const missing = (ms: number): UntilResult => (elapsedMs > ms ? { status: 'failed', message: `The ${u.kind} ${u.name} is gone` } : null);
  switch (u.type) {
    case 'phase': {
      if (o === undefined) return null;
      if (o === null) return missing(u.missingMs ?? 30_000);
      const ph: string = o.status?.phase ?? '';
      const said = statusReason(o) ?? (ph ? phaseWords(ph) : undefined);
      if (u.generation && (o.status?.observedGeneration ?? 0) < u.generation) return { status: 'running', message: 'Waiting for Cloister to see the change' };
      if (u.done.includes(ph)) return { status: 'done', message: said, progress: 100 };
      if (u.warn?.includes(ph)) return { status: 'warning', message: said };
      if (u.failed.includes(ph)) return { status: 'failed', message: said };
      return { status: 'running', message: said, progress: progressOf(o) };
    }
    case 'field': {
      if (o === undefined) return null;
      if (o === null) return missing(30_000);
      if (at(o, u.path) === u.value) return { status: 'done', message: `${u.path.split('.').pop()} is ${String(u.value)}` };
      const ph: string = o.status?.phase ?? '';
      if (u.failed?.includes(ph)) return { status: 'failed', message: statusReason(o) ?? phaseWords(ph) };
      return { status: 'running', message: statusReason(o) };
    }
    case 'run': {
      if (o === undefined) return null;
      if (o === null) return missing(30_000);
      const run = at(o, u.path) as { result?: string; message?: string; [k: string]: unknown } | undefined;
      if (!run || run[u.stamp] === u.before) {
        const refused = u.annotation && !o.metadata.annotations?.[u.annotation] && elapsedMs > 15_000;
        return refused ? { status: 'failed', message: 'Cloister did not take it: the events of the cluster say why' } : { status: 'running', message: 'Waiting for Cloister to see the request' };
      }
      if (run.result === 'Running') return { status: 'running', message: run.message };
      return run.result === 'Failed' ? { status: 'failed', message: run.message || 'It failed' } : { status: 'done', message: run.message || 'Done' };
    }
    case 'gone':
      if (o === null) return { status: 'done', message: 'Deleted' };
      return o === undefined ? null : { status: 'running', message: statusReason(o) };
    case 'exists':
      return o ? { status: 'done' } : null;
  }
}

/** One resolver step for every running task (pure: the caller applies the updates). */
export function resolveTasks(list: Task[], get: Lookup, now: number): { id: string; patch: Partial<Task> }[] {
  const out: { id: string; patch: Partial<Task> }[] = [];
  for (const t of list) {
    if (t.status !== 'running' || !t.until) continue;
    const elapsed = now - t.started;
    const r = checkUntil(t.until, get, elapsed);
    if (r && r.status !== 'running') out.push({ id: t.id, patch: { status: r.status, message: r.message, progress: r.progress } });
    else if (t.timeoutMs && elapsed > t.timeoutMs)
      out.push({ id: t.id, patch: { status: 'warning', message: r?.message ? `Not confirmed yet (${r.message})` : 'Not confirmed yet: check the target' } });
    else if (r && (r.progress !== undefined || r.message)) out.push({ id: t.id, patch: { progress: r.progress, ...(r.message ? { message: r.message } : {}) } });
  }
  return out;
}
