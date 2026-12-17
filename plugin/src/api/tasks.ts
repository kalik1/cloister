/*
 * Running operations as tasks (src/model/tasks.ts): runTask records the
 * API call and, with `until`, keeps the task running until the live
 * objects confirm the outcome; useTaskResolver (mounted once, in the
 * shell) checks every running task against useCloister()'s lists every
 * 4 seconds.
 */

import React from 'react';
import { resolveTasks, Task, tasks, TaskTarget, Until } from '../model/tasks';
import { currentCluster, errorText } from './client';
import { useCloister } from './context';

export interface RunOptions {
  /** What is done, with its verb: "Upgrade demo to v1.34.2". */
  title: string;
  target?: TaskTarget;
  detail?: string;
  until?: Until;
  /** The condition, once the result is known (an object created with generateName). */
  untilFrom?: (result: any) => Until | undefined;
  timeoutMs?: number;
}

/**
 * Runs `fn` as a task. `fn` may return the message to show ("Created").
 * Resolves with its result; on error the task is failed and a readable
 * Error is thrown, so dialogs can stay open and show it.
 */
export async function runTask<T>(opts: RunOptions, fn: () => Promise<T>, message?: (r: T) => string | undefined): Promise<T> {
  tasks.useCluster(currentCluster());
  const task: Task = tasks.add({ title: opts.title, target: opts.target, detail: opts.detail, until: opts.until, ...(opts.timeoutMs ? { timeoutMs: opts.timeoutMs } : {}) });
  try {
    const out = await fn();
    const msg = message?.(out);
    const until = opts.until ?? opts.untilFrom?.(out);
    if (!until) tasks.update(task.id, { status: 'done', message: msg ?? 'Done' });
    else tasks.update(task.id, { until, ...(msg ? { message: msg } : {}) });
    return out;
  } catch (e) {
    const msg = errorText(e);
    tasks.update(task.id, { status: 'failed', message: msg });
    throw new Error(msg);
  }
}

export function useTasks(): Task[] {
  const cluster = currentCluster();
  React.useEffect(() => tasks.useCluster(cluster), [cluster]);
  return React.useSyncExternalStore(tasks.subscribe, tasks.getSnapshot);
}

/** Resolves running tasks against the live objects, and times them out. Mount once. */
export function useTaskResolver() {
  const v = useCloister();
  const ref = React.useRef(v.get);
  ref.current = v.get;
  React.useEffect(() => {
    tasks.useCluster(v.cluster);
    const tick = () => {
      for (const u of resolveTasks(tasks.running(), (k, n, name) => ref.current(k, n, name), Date.now())) tasks.update(u.id, u.patch);
    };
    tick();
    const id = window.setInterval(tick, 4000);
    return () => window.clearInterval(id);
  }, [v.cluster]);
}
