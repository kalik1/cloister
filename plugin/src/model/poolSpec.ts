/*
 * NodePools as the console edits them: a new pool, what is wrong with one
 * (the rules of the CRD, of Kubernetes' node labels and taints, and of the
 * version skew), what a change does to the nodes that run, and the
 * changes behind the buttons (scale, pause, replace all, upgrade).
 */

import { MIGRATE_NEEDS_NETWORK, networkRefusal, runtimeClassRefusal } from './allowed';
import { count, nodesOf, spanWords } from './format';
import { cpNamespace } from './names';
import { SchemaProblem, validate,Values } from './schemaForm';
import { ANNOTATIONS, API_GROUP, API_VERSION, HostedCluster, NodePool, NodePoolSpec, NodeProvider, RolloutSpec, Taint } from './types';
import { compareVersions, currentVersion, parseVersion } from './version';

/** A problem of a form: the dotted field it belongs to. `warn` does not stop the change. */
export interface FieldProblem {
  field: string;
  text: string;
  warn?: boolean;
}

export const MAX_REPLICAS = 500;
const MAX_POOL_NAME = 40;

/** The provider's schema, or null when it has none. */
export const schemaOf = (p: NodeProvider | null | undefined) => (p?.spec.parametersSchema ?? null) as Parameters<typeof validate>[0];

export function newPool(o: { cluster: string; provider: string; name: string; replicas?: number; parameters?: Values; sshAuthorizedKeys?: string[] }): NodePool {
  return {
    apiVersion: API_VERSION,
    kind: 'NodePool',
    metadata: { name: o.name, namespace: cpNamespace(o.cluster) },
    spec: {
      clusterName: o.cluster,
      provider: o.provider,
      replicas: o.replicas ?? 1,
      ...(o.parameters && Object.keys(o.parameters).length ? { parameters: o.parameters } : {}),
      ...(o.sshAuthorizedKeys?.length ? { sshAuthorizedKeys: o.sshAuthorizedKeys } : {}),
    },
  };
}

/** "workers", "workers-2", ...: the first name that is free. */
export function freeName(base: string, taken: string[]): string {
  if (!taken.includes(base)) return base;
  let i = 2;
  while (taken.includes(`${base}-${i}`)) i++;
  return `${base}-${i}`;
}

/* ------------------------------------------------------------- problems */

export function poolNameProblem(name: string, taken: string[] = []): string | null {
  if (!name) return 'Give the pool a name.';
  if (name.length > MAX_POOL_NAME) return `At most ${MAX_POOL_NAME} characters.`;
  if (!/^[a-z]([-a-z0-9]*[a-z0-9])?$/.test(name)) return 'Lower case letters, digits and "-", starting with a letter and ending with a letter or digit.';
  if (taken.includes(name)) return `This cluster has a pool named ${name}.`;
  return null;
}

const LABEL_NAME = /^[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$/;
const DNS = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$/;

/** Why a text is not a label or taint key, or null. */
export function keyProblem(key: string): string | null {
  const parts = key.split('/');
  const name = parts.pop() ?? '';
  if (parts.length > 1 || !LABEL_NAME.test(name) || (parts.length && (!DNS.test(parts[0]) || parts[0].length > 253))) return `${key || 'An empty key'} is not a valid key: use letters, digits, "-", "_" and ".", with an optional domain before "/".`;
  return null;
}

/** Why a node cannot register with this label, or null. */
export function nodeLabelProblem(key: string, value: string): string | null {
  const bad = keyProblem(key);
  if (bad) return bad;
  if (value && !LABEL_NAME.test(value)) return `The value of ${key} must be at most 63 letters, digits, "-", "_" or ".".`;
  const domain = key.includes('/') ? key.split('/')[0] : '';
  const reserved = /(^|\.)(kubernetes|k8s)\.io$/.test(domain);
  if (reserved && !/(^|\.)(node|kubelet)\.kubernetes\.io$/.test(domain)) return `${key}: a node may not give itself a label of ${domain}, its kubelet would not start. Use a domain of your own.`;
  return null;
}

export const TAINT_EFFECTS: { value: Taint['effect']; label: string }[] = [
  { value: 'NoSchedule', label: 'No new pods without a toleration' },
  { value: 'PreferNoSchedule', label: 'Avoid, if there is room elsewhere' },
  { value: 'NoExecute', label: 'No pods without a toleration, also those that run' },
];

export function taintProblem(t: Taint, others: Taint[] = []): string | null {
  const bad = keyProblem(t.key);
  if (bad) return bad;
  if (t.value && !LABEL_NAME.test(t.value)) return `The value of ${t.key} must be at most 63 letters, digits, "-", "_" or ".".`;
  if (others.some(o => o !== t && o.key === t.key && o.effect === t.effect)) return `${t.key} is there twice with the effect ${t.effect}.`;
  return null;
}

/** A count ("2") or a share ("25%") of the pool; null when the text is neither. */
export function intOrPercent(v: number | string | undefined, replicas: number, roundUp: boolean): number | null {
  if (v === undefined) return null;
  if (typeof v === 'number') return Number.isInteger(v) && v >= 0 ? v : null;
  const m = /^(\d+)%$/.exec(v.trim());
  if (m) return (roundUp ? Math.ceil : Math.floor)((+m[1] * replicas) / 100);
  return /^\d+$/.test(v.trim()) ? +v : null;
}

/** "1" becomes the number 1, "25%" stays a text: how Kubernetes tells them apart. */
export const asIntOrString = (v: string | undefined): number | string | undefined => (v === undefined || v.trim() === '' ? undefined : /^\d+$/.test(v.trim()) ? +v : v.trim());

const isCountOrShare = (x: string) => /^(\d+|\d+%)$/.test(x);

function rolloutProblems(r: RolloutSpec | undefined): FieldProblem[] {
  const out: FieldProblem[] = [];
  const surge = r?.maxSurge ?? 1;
  const down = r?.maxUnavailable ?? 0;
  for (const [k, v] of [['maxSurge', surge], ['maxUnavailable', down]] as const) if (!isCountOrShare(String(v))) out.push({ field: `rollout.${k}`, text: 'A number, or a share as 25%.' });
  if (!out.length && /^0+%?$/.test(String(surge)) && /^0+%?$/.test(String(down))) out.push({ field: 'rollout.maxSurge', text: 'With no extra node and none missing, no node could ever be replaced. Allow at least one of the two.' });
  if ((r?.drainTimeoutSeconds ?? 0) < 0) out.push({ field: 'rollout.drainTimeoutSeconds', text: 'Zero or more seconds.' });
  return out;
}

export interface PoolContext {
  cluster?: HostedCluster | null;
  provider?: NodeProvider | null;
  /** Names of the cluster's other pools. */
  taken?: string[];
  /** A pool that exists keeps its name, cluster and provider. */
  existing?: boolean;
}

/** Why nodes of this provider cannot be added to this cluster, or null. The fix is in the text. */
export function providerRefusal(p: NodeProvider, cluster: HostedCluster | null | undefined): string | null {
  if (p.spec.enabled === false) return `${p.spec.displayName} is turned off. An administrator can turn it on under Providers.`;
  if (p.status && !p.status.ready) return p.status.missing?.length ? `It needs ${p.status.missing.join(', ')}, which this cluster does not have.` : p.status.conditions?.find(c => c.status === 'False')?.message ?? `${p.spec.displayName} is not ready.`;
  if (!cluster) return null;
  const owner = cluster.spec.infrastructureProvider;
  if (owner && owner !== p.metadata.name) return `Every pool of ${cluster.metadata.name} runs on ${owner}: an external provider owns the whole cluster.`;
  if (!owner && p.spec.type === 'ClusterAPI') return `${p.spec.displayName} must own the whole cluster: choose it when you create the cluster.`;
  if (cluster.spec.endpoint?.type === 'Passthrough' && (p.spec.type === 'ClusterAPI' || p.spec.driver === 'metal')) return "People reach this cluster's API server by name on port 443, but its nodes cannot use the name: they need the API server and Konnectivity on an address of their own. With Passthrough that address is the control plane's Service, inside this cluster, where physical and cloud machines cannot reach it. The endpoint cannot change after the cluster is made: for these machines, make a cluster with NodePort or LoadBalancer.";
  return null;
}

export function poolProblems(pool: NodePool, ctx: PoolContext = {}): FieldProblem[] {
  const s = pool.spec;
  const out: FieldProblem[] = [];
  const say = (field: string, text: string | null | undefined, warn = false) => text && out.push({ field, text, ...(warn ? { warn } : {}) });
  if (!ctx.existing) say('metadata.name', poolNameProblem(pool.metadata.name, ctx.taken));
  if (!s.provider) say('provider', 'Choose where the nodes run.');
  else if (ctx.provider && !ctx.existing) say('provider', providerRefusal(ctx.provider, ctx.cluster));
  if (ctx.provider?.spec.isolation.level === 'SharedKernel' && ctx.cluster && !ctx.cluster.spec.isolation?.allowSharedKernel) say('provider', `${ctx.cluster.metadata.name} does not accept nodes that share this cluster's kernel.`);
  // Both are the operator's rules (operator/internal/core/pool_validate.go).
  if (ctx.provider?.spec.driver === 'pod' && ctx.cluster?.spec.networking?.cni === 'Flannel') say('provider', 'Flannel needs a kernel module that a pod cannot load: nodes in pods work with Calico.');
  if (ctx.provider?.spec.driver === 'metal' && s.autoscaling?.min === 0) say('autoscaling.min', 'At least 1: the autoscaler cannot know how big the next physical machine is.');
  const n = s.replicas ?? 1;
  if (!Number.isInteger(n) || n < 0 || n > MAX_REPLICAS) say('replicas', `From 0 to ${MAX_REPLICAS} nodes.`);
  if (s.autoscaling) {
    const { min, max } = s.autoscaling;
    if (!Number.isInteger(min) || min < 0) say('autoscaling.min', 'Zero or more.');
    if (!Number.isInteger(max) || max < 1) say('autoscaling.max', 'One or more.');
    else if (max > MAX_REPLICAS) say('autoscaling.max', `At most ${MAX_REPLICAS}.`);
    else if (min > max) say('autoscaling.min', 'The least is more than the most.');
  }
  say('kubernetesVersion', poolVersionProblem(s.kubernetesVersion, ctx.cluster));
  for (const p of ctx.provider ? validate(schemaOf(ctx.provider), s.parameters ?? {}) : ([] as SchemaProblem[])) say(p.path ? `parameters.${p.path}` : 'parameters', p.text);
  // The operator's rules for what a cluster lets its pools choose (operator/internal/infra/allowed.go, parameters.go).
  if (ctx.provider?.spec.driver === 'vm') {
    say('parameters.network', networkRefusal(ctx.cluster, s.parameters?.network));
    if (s.parameters?.evictionStrategy === 'LiveMigrate' && !s.parameters?.network) say('parameters.evictionStrategy', MIGRATE_NEEDS_NETWORK);
  }
  if (ctx.provider?.spec.driver === 'pod') say('parameters.runtimeClassName', runtimeClassRefusal(ctx.cluster, s.parameters?.runtimeClassName));
  for (const [k, v] of Object.entries(s.labels ?? {})) say('labels', nodeLabelProblem(k, v));
  for (const t of s.taints ?? []) say('taints', taintProblem(t, s.taints));
  out.push(...rolloutProblems(s.rollout));
  const h = s.healthCheck;
  for (const k of ['unhealthyAfterSeconds', 'startupTimeoutSeconds'] as const) if (h?.[k] !== undefined && !(h[k]! >= 60)) say(`healthCheck.${k}`, 'At least 60 seconds.');
  if (h?.maxUnhealthy !== undefined && !isCountOrShare(String(h.maxUnhealthy))) say('healthCheck.maxUnhealthy', 'A number, or a share as 40%.');
  for (const k of s.sshAuthorizedKeys ?? []) say('sshAuthorizedKeys', sshKeyProblem(k));
  return out;
}

export const blocking = (p: FieldProblem[]) => p.filter(x => !x.warn);
export const problemOf = (p: FieldProblem[], field: string): string | null => p.find(x => x.field === field)?.text ?? null;

/** Why a text is not a public SSH key, or null. A private key is refused loudly. */
export function sshKeyProblem(k: string): string | null {
  if (/PRIVATE KEY/.test(k)) return 'This is a private key: never share it. Paste the public one, the file that ends in .pub.';
  return /^(ssh-(ed25519|rsa)|ecdsa-sha2-nistp(256|384|521)|sk-(ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com) [A-Za-z0-9+/]+={0,3}( .*)?$/.test(k.trim())
    ? null
    : 'Not a public SSH key: it starts with ssh-ed25519 or ssh-rsa, as in the file id_ed25519.pub.';
}

/** Why the nodes cannot run this version, or null: never newer than the control plane, at most three minors older. */
export function poolVersionProblem(v: string | undefined, cluster: HostedCluster | null | undefined): string | null {
  if (!v) return null;
  const want = parseVersion(v);
  if (!want || !/^v1\.\d+\.\d+$/.test(v)) return 'Write it as v1.34.2.';
  const cp = cluster ? currentVersion(cluster) : undefined;
  const cur = parseVersion(cp);
  if (!cur) return null;
  if (compareVersions(v, cp) > 0) return `Nodes cannot be newer than the control plane (${cp}): upgrade it first.`;
  if (cur.minor - want.minor > 3) return `At most three minor versions older than the control plane (${cp}).`;
  return null;
}

/* ------------------------------------------------- what a change does */

/** The fields a pool can change without touching its nodes. */
const QUIET: (keyof NodePoolSpec)[] = ['replicas', 'autoscaling', 'rollout', 'healthCheck', 'paused', 'clusterName', 'provider'];

const FIELD_WORDS: Partial<Record<keyof NodePoolSpec, string>> = {
  parameters: 'the node settings',
  kubernetesVersion: 'the Kubernetes version',
  labels: 'the labels',
  taints: 'the taints',
  sshAuthorizedKeys: 'the SSH keys',
  preJoinCommands: 'the commands before the join',
  postJoinCommands: 'the commands after the join',
};

/** The same with the keys sorted and empty values dropped: how two specs are compared. */
function canonical(v: unknown): string {
  return JSON.stringify(v, (_k, x) => {
    if (x && typeof x === 'object' && !Array.isArray(x)) {
      const e = Object.entries(x).filter(([, y]) => y !== undefined);
      return e.length ? Object.fromEntries(e.sort(([a], [b]) => (a < b ? -1 : 1))) : undefined;
    }
    return Array.isArray(x) && !x.length ? undefined : x;
  }) ?? '';
}

export interface ChangeEffect {
  /** Every node is replaced by a new one. */
  replaces: boolean;
  /** What causes it, in words. */
  because: string[];
  /** Nodes added (positive) or removed (negative). */
  nodes: number;
}

export function changeEffect(before: NodePoolSpec, after: NodePoolSpec): ChangeEffect {
  const keys = [...new Set([...Object.keys(before), ...Object.keys(after)])] as (keyof NodePoolSpec)[];
  const because = keys.filter(k => !QUIET.includes(k) && canonical(before[k]) !== canonical(after[k])).map(k => FIELD_WORDS[k] ?? k);
  return { replaces: because.length > 0, because, nodes: after.autoscaling ? 0 : (after.replicas ?? 1) - (before.replicas ?? 1) };
}

/** How nodes are replaced, in one sentence people can plan with. */
export function rolloutWords(r: RolloutSpec | undefined, replicas: number): string {
  const surge = intOrPercent(r?.maxSurge ?? 1, replicas, true) ?? 1;
  const down = intOrPercent(r?.maxUnavailable ?? 0, replicas, false) ?? 0;
  const drain = r?.drainTimeoutSeconds ?? 600;
  const how =
    surge && !down
      ? `${count(surge, 'new node')} at a time ${surge === 1 ? 'joins' : 'join'} before ${surge === 1 ? 'an old one leaves' : 'the old ones leave'}, so the pool never has fewer nodes`
      : surge
      ? `up to ${count(surge, 'node')} more and ${count(down, 'node')} fewer than wanted at any time`
      : `${count(Math.max(down, 1), 'node')} at a time ${down > 1 ? 'leave' : 'leaves'} before ${down > 1 ? 'new ones join' : 'a new one joins'}: it takes no extra room`;
  return `${how}. ${drain ? `Pods get ${spanWords(drain * 1000)} to move away from a node; after that it goes anyway.` : 'A node waits for its pods to move away, however long it takes.'}`;
}

/** What an edit does, one line each, for the change preview. */
export function effectLines(before: NodePool, after: NodePool): string[] {
  const e = changeEffect(before.spec, after.spec);
  const n = after.spec.replicas ?? 1;
  const out: string[] = [];
  if (e.nodes > 0) out.push(`${count(e.nodes, 'node is', 'nodes are')} added.`);
  if (e.nodes < 0) out.push(`${count(-e.nodes, 'node is', 'nodes are')} drained and deleted, with everything on ${e.nodes === -1 ? 'its disk' : 'their disks'}.`);
  if (e.replaces) out.push(`Every node is replaced, because ${e.because.join(' and ')} changed: ${rolloutWords(after.spec.rollout, n)}`);
  if (!!before.spec.autoscaling !== !!after.spec.autoscaling) out.push(after.spec.autoscaling ? `The autoscaler keeps the pool between ${after.spec.autoscaling.min} and ${after.spec.autoscaling.max} nodes, from what pods ask for.` : 'The autoscaler stops; the pool keeps the number of nodes you set.');
  if (!out.length) out.push('No node is touched.');
  if (after.spec.paused) out.push('The pool is paused: nothing of this happens until you resume it.');
  return out;
}

/* -------------------------------------------------- one-button changes */

const edit = (p: NodePool, spec: Partial<NodePoolSpec>): NodePool => {
  const next = { ...p.spec, ...spec } as Record<string, unknown>;
  for (const k of Object.keys(next)) if (next[k] === undefined) delete next[k];
  return { ...p, spec: next as unknown as NodePoolSpec };
};

/** Why the pool cannot be scaled by hand, or null. */
export function scaleRefusal(p: NodePool): string | null {
  if (p.metadata.deletionTimestamp) return 'The pool is being deleted.';
  if (p.spec.autoscaling) return `The autoscaler sets the number of nodes (${p.spec.autoscaling.min} to ${p.spec.autoscaling.max}): change its bounds instead.`;
  if (p.spec.paused) return 'The pool is paused: resume it first.';
  return null;
}

export const scaled = (p: NodePool, replicas: number) => edit(p, { replicas: Math.max(0, Math.min(MAX_REPLICAS, replicas)) });
export const withPaused = (p: NodePool, paused: boolean) => edit(p, { paused: paused || undefined });
export const withVersion = (p: NodePool, version: string | undefined) => edit(p, { kubernetesVersion: version });

/** Asks for every node to be replaced once. */
export const rotated = (p: NodePool, now: number): NodePool => ({
  ...p,
  metadata: { ...p.metadata, annotations: { ...p.metadata.annotations, [ANNOTATIONS.rotateNow]: new Date(now).toISOString() } },
});

/** Asks the controller to act on one machine of the pool (operator/api/v1alpha1/common.go); it removes the annotation when it did. */
export const MACHINE_ASKS = { replace: `${API_GROUP}/replace-machine`, remove: `${API_GROUP}/remove-machine` } as const;
export type MachineAsk = keyof typeof MACHINE_ASKS;

export const withMachineAsk = (p: NodePool, ask: MachineAsk, machine: string): NodePool => ({ ...p, metadata: { ...p.metadata, annotations: { ...p.metadata.annotations, [MACHINE_ASKS[ask]]: machine } } });

/** Why one machine of the pool cannot be replaced or removed now, or null. */
export function machineAskRefusal(p: NodePool, ask: MachineAsk): string | null {
  if (p.metadata.deletionTimestamp) return 'The pool is being deleted.';
  if (p.spec.paused) return 'The pool is paused: resume it first.';
  const busy = Object.values(MACHINE_ASKS).map(a => p.metadata.annotations?.[a]).find(Boolean);
  if (busy) return `Cloister is still acting on ${busy}: wait for it.`;
  return ask === 'remove' ? scaleRefusal(p) : null;
}

/** The versions a pool's nodes can be moved to now, newest first. */
export function poolVersionTargets(p: NodePool, c: HostedCluster, offered: string[]): string[] {
  const cp = currentVersion(c);
  const now = p.status?.version || p.spec.kubernetesVersion;
  return [...new Set([cp, ...offered])].filter(v => !!v && !poolVersionProblem(v, c) && compareVersions(v, now) > 0).sort((a, b) => compareVersions(b, a));
}

/** The numbers of a pool in words: "2 of 3 nodes ready". */
export function poolCountWords(p: NodePool): string {
  const want = p.spec.replicas ?? 1;
  const ready = p.status?.readyReplicas ?? 0;
  if (!want && !ready) return 'No nodes';
  return `${nodesOf(ready, want)} ready`;
}
