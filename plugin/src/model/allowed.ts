/*
 * What a hosted cluster lets its pools choose: the other networks of its
 * node VMs and the runtime classes of its node pods. Network policies do
 * not bind such a network, and a runtime class can loosen what holds a pod,
 * so a pool cannot take one freely: the cluster names them
 * (spec.isolation.allowedNetworks, allowedRuntimeClasses) and the operator
 * refuses the rest (operator/internal/infra/allowed.go).
 */

import { nodesNamespace } from './names';
import { HostedCluster } from './types';

export const WHO_ALLOWS = 'Who manages the cluster can add one in its isolation settings.';

/** "namespace/name": a name alone is a network of the cluster's nodes namespace, on both sides. */
export const fullNetwork = (cluster: string, name: string): string => (name.includes('/') ? name : `${nodesNamespace(cluster)}/${name}`);

/** The networks the cluster allows, each as "namespace/name", in order. */
export function allowedNetworks(c: HostedCluster | null | undefined): string[] {
  return c ? [...new Set((c.spec.isolation?.allowedNetworks ?? []).map(n => fullNetwork(c.metadata.name, n)))].sort() : [];
}

export const allowedRuntimeClasses = (c: HostedCluster | null | undefined): string[] => [...new Set(c?.spec.isolation?.allowedRuntimeClasses ?? [])].sort();

const NAME = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;
const DOTTED = /^[a-z0-9]([-.a-z0-9]*[a-z0-9])?$/;

/** Why an entry of allowedNetworks cannot be a network's name, or null: an entry that names nothing would allow nothing. */
export function networkNameProblem(n: string): string | null {
  const parts = n.split('/');
  const [ns, name] = parts.length === 2 ? parts : ['default', parts[0]];
  return parts.length <= 2 && NAME.test(ns) && DOTTED.test(name) && n.length <= 253 ? null : `${n} is not the name of a network: write it as namespace/name.`;
}

/** Why an entry of allowedRuntimeClasses cannot be a runtime class, or null. */
export const runtimeClassNameProblem = (n: string): string | null => (DOTTED.test(n) && n.length <= 253 ? null : `${n} is not the name of a runtime class: small letters, digits, "-" and ".".`);

/** Why a pool of this cluster cannot use the network, or null. Empty is the pod network: always fine. */
export function networkRefusal(c: HostedCluster | null | undefined, network: unknown): string | null {
  if (!c || typeof network !== 'string' || !network) return null;
  if (allowedNetworks(c).includes(fullNetwork(c.metadata.name, network))) return null;
  return `${c.metadata.name} does not allow its nodes on the network ${fullNetwork(c.metadata.name, network)}. Who manages the cluster can add it in its isolation settings.`;
}

/** Why a pool of this cluster cannot use the runtime class, or null. Empty is this cluster's default runtime. */
export function runtimeClassRefusal(c: HostedCluster | null | undefined, name: unknown): string | null {
  if (!c || typeof name !== 'string' || !name) return null;
  if (allowedRuntimeClasses(c).includes(name)) return null;
  return `${c.metadata.name} does not allow the runtime class ${name} for its nodes. Who manages the cluster can add it in its isolation settings.`;
}

/** A node VM that moves while it runs keeps its address only on a network of its own. */
export const MIGRATE_NEEDS_NETWORK = 'To move while it runs a node needs a network other than the pod network: there it would get another address and leave its cluster.';

/** Why a problem's text names: allowed networks that this cluster does not have (deleted, or mistyped). */
export function missingNetworks(c: HostedCluster | null | undefined, found: string[] | null): string[] {
  return found ? allowedNetworks(c).filter(n => !found.includes(n)) : [];
}
