/*
 * Kubernetes versions and the rules of an upgrade: the control plane moves
 * up one minor at a time and never down; a pool's nodes are never newer
 * than it and at most three minors older.
 */

import { HostedCluster, NodePool } from './types';

export interface Version {
  major: number;
  minor: number;
  patch: number;
}

export function parseVersion(v: string | null | undefined): Version | null {
  const m = /^v?(\d+)\.(\d+)\.(\d+)/.exec(v ?? '');
  return m ? { major: +m[1], minor: +m[2], patch: +m[3] } : null;
}

/** Negative when a is older than b; unparsable versions are the oldest. */
export function compareVersions(a: string | null | undefined, b: string | null | undefined): number {
  const x = parseVersion(a);
  const y = parseVersion(b);
  if (!x || !y) return (x ? 1 : 0) - (y ? 1 : 0);
  return x.major - y.major || x.minor - y.minor || x.patch - y.patch;
}

/** "1.34" of v1.34.2. */
export function minorOf(v: string | null | undefined): string {
  const p = parseVersion(v);
  return p ? `${p.major}.${p.minor}` : '';
}

export type UpgradeKind = 'patch' | 'minor';

export interface UpgradeTarget {
  version: string;
  kind: UpgradeKind;
}

/** The version the control plane is asked to run, and runs when it has reached it. */
export const currentVersion = (c: HostedCluster) => c.status?.version || c.spec.kubernetesVersion;

/** The offered versions this control plane can move to now, newest first: newer patches of its minor, and the next minor. */
export function upgradeTargets(current: string, offered: string[]): UpgradeTarget[] {
  const cur = parseVersion(current);
  if (!cur) return [];
  return offered
    .map(version => ({ version, p: parseVersion(version) }))
    .filter((x): x is { version: string; p: Version } => !!x.p && x.p.major === cur.major && compareVersions(x.version, current) > 0 && x.p.minor <= cur.minor + 1)
    .sort((a, b) => compareVersions(b.version, a.version))
    .map(x => ({ version: x.version, kind: x.p.minor === cur.minor ? 'patch' : 'minor' }));
}

/** The version to propose first: fixes for the minor it runs, else the newest it can go to. */
export const proposedTarget = (targets: UpgradeTarget[]): UpgradeTarget | undefined => targets.find(t => t.kind === 'patch') ?? targets[0];

/** Versions offered that are more than one minor ahead: reached step by step. */
export function laterVersions(current: string, offered: string[]): string[] {
  const cur = parseVersion(current);
  if (!cur) return [];
  return offered.filter(v => (parseVersion(v)?.minor ?? 0) > cur.minor + 1);
}

/** The version a pool's nodes are asked to run: its own, else the control plane's. */
export const poolTarget = (p: NodePool, c: HostedCluster) => p.spec.kubernetesVersion || c.spec.kubernetesVersion;

export interface PoolSkew {
  pool: NodePool;
  version: string;
  /** Follows the control plane on its own. */
  follows: boolean;
  minorsBehind: number;
  /** The upgrade would leave this pool too old for the control plane. */
  blocks: boolean;
}

/** How the pools stand against a control plane version. */
export function poolSkews(pools: NodePool[], c: HostedCluster, target: string): PoolSkew[] {
  const t = parseVersion(target);
  return pools.map(pool => {
    const version = pool.status?.version || poolTarget(pool, c);
    const follows = !pool.spec.kubernetesVersion;
    const p = parseVersion(version);
    const minorsBehind = t && p ? t.minor - p.minor : 0;
    return { pool, version, follows, minorsBehind, blocks: minorsBehind > 3 };
  });
}
