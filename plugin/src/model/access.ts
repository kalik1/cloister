/* Who has access to a hosted cluster (spec.access), and changes to that list. */

import { AccessSpec, HostedCluster, Subject } from './types';

export type Level = 'admins' | 'viewers';

export interface AccessRow {
  subject: Subject;
  level: Level;
}

export const SUBJECT_WORDS: Record<Subject['kind'], string> = { User: 'User', Group: 'Group', ServiceAccount: 'Service account' };
export const LEVEL_TITLES: Record<Level, string> = { admins: 'Administrator', viewers: 'Look only' };

export const sameSubject = (a: Subject, b: Subject) => a.kind === b.kind && a.name === b.name && (a.namespace ?? '') === (b.namespace ?? '');

export const accessRows = (c: HostedCluster): AccessRow[] => (['admins', 'viewers'] as const).flatMap(level => (c.spec.access?.[level] ?? []).map(subject => ({ subject, level })));

/** A subject as RBAC wants it, without what its kind does not use. */
export function tidySubject(s: Subject): Subject {
  return { kind: s.kind, name: s.name.trim(), ...(s.kind === 'ServiceAccount' && s.namespace ? { namespace: s.namespace.trim() } : {}) };
}

export function subjectProblem(s: Subject, have: AccessRow[]): string | null {
  if (!s.name.trim()) return `Type the ${s.kind === 'User' ? "user's" : s.kind === 'Group' ? "group's" : "service account's"} name.`;
  if (s.kind === 'ServiceAccount' && !s.namespace?.trim()) return 'Type the namespace of the service account.';
  if (s.kind === 'Group' && s.name.trim() === 'system:unauthenticated') return 'This would let in anyone, without signing in.';
  const t = tidySubject(s);
  return have.some(r => sameSubject(r.subject, t)) ? 'It is in the list already.' : null;
}

/** The access list after adding (level) or removing (null) a subject; an empty list is left out. What else spec.access holds stays. */
export function withAccess(c: HostedCluster, s: Subject, level: Level | null): HostedCluster {
  const after: HostedCluster = JSON.parse(JSON.stringify(c));
  const next: AccessSpec = { ...after.spec.access };
  for (const l of ['admins', 'viewers'] as const) {
    const list = (after.spec.access?.[l] ?? []).filter(x => !sameSubject(x, s));
    if (l === level) list.push(tidySubject(s));
    if (list.length) next[l] = list;
    else delete next[l];
  }
  if (Object.keys(next).length) after.spec.access = next;
  else delete after.spec.access;
  return after;
}
