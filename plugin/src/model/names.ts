/*
 * Names Cloister derives from a hosted cluster's name (operator/api
 * common.go, docs/ARCHITECTURE.md "Names"), and the rules for new names.
 */

import { HostedCluster } from './types';

/** The namespace of the control plane, etcd, keys, NodePools and Cluster API objects. */
export const cpNamespace = (cluster: string) => `cloister-${cluster}`;
/** The namespace of the node workloads (VMs, node pods). */
export const nodesNamespace = (cluster: string) => `cloister-${cluster}-nodes`;

/** The namespaces of a cluster: as its status says, else as they will be named. */
export function namespacesOf(c: HostedCluster): { cp: string; nodes: string } {
  return { cp: c.status?.controlPlaneNamespace || cpNamespace(c.metadata.name), nodes: c.status?.nodesNamespace || nodesNamespace(c.metadata.name) };
}

/** The hosted cluster a namespace name belongs to, by its name alone; null for others and for cloister-system. */
export function clusterOfNamespace(ns: string): { cluster: string; part: 'control-plane' | 'nodes' } | null {
  if (!ns.startsWith('cloister-') || ns === 'cloister-system') return null;
  const rest = ns.slice('cloister-'.length);
  if (!rest) return null;
  return rest.endsWith('-nodes') ? { cluster: rest.slice(0, -'-nodes'.length), part: 'nodes' } : { cluster: rest, part: 'control-plane' };
}

/** A cluster's name for people: its display name, else its name. */
export const titleOf = (c: HostedCluster) => c.spec.displayName?.trim() || c.metadata.name;

/** A DNS-1123 label, or why it is not one. */
export function nameProblem(name: string, max = 63): string | null {
  if (!name) return 'Give it a name.';
  if (name.length > max) return `At most ${max} characters.`;
  if (!/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(name)) return 'Lower case letters, digits and "-" only, starting and ending with a letter or digit.';
  return null;
}

/** A HostedCluster's name: at most 40 characters, "system" and "...-nodes" are reserved (its CRD's rules). */
export function clusterNameProblem(name: string, taken: string[] = []): string | null {
  const p = nameProblem(name, 40);
  if (p) return p;
  if (name === 'system' || name.endsWith('-nodes')) return 'This name is reserved: Cloister uses it for its own namespaces.';
  if (taken.includes(name)) return 'A hosted cluster with this name exists already.';
  return null;
}

/** A name from any text: "My Lab 2" to "my-lab-2". */
export function slug(text: string, max = 40): string {
  return text
    .toLowerCase()
    .normalize('NFKD')
    .replace(/[^a-z0-9]+/g, '-')
    .slice(0, max)
    .replace(/^-+|-+$/g, '');
}
