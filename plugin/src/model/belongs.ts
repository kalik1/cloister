/*
 * Which hosted cluster an object of this cluster belongs to, and what it
 * is for it: from Cloister's labels, else (a namespace made before the
 * labels were read) from its name. For the sections in Headlamp's own
 * pages.
 */

import { clusterOfNamespace } from './names';
import { LABELS, Obj } from './types';

export interface Belongs {
  cluster: string;
  pool?: string;
  machine?: string;
  /** What it is, as a sentence about "this". */
  text: string;
}

const ROLE_TEXT: Record<string, string> = {
  'control-plane': 'This pod is its API server, controller manager and scheduler. The hosted cluster does not answer without it.',
  etcd: 'This pod is a member of its etcd, the database that holds every object of the hosted cluster. Do not delete its volume.',
  'etcd-snapshot': 'This pod takes a snapshot of its etcd.',
  autoscaler: 'This pod makes its node pools larger and smaller.',
  node: 'This pod is one of its nodes. Deleting it makes Cloister build a new one; what ran on it moves.',
  'node-vm': 'This is one of its nodes. Deleting it makes Cloister build a new one; what ran on it moves.',
};

const MANAGED = 'app.kubernetes.io/managed-by';

export function belongsTo(o: Obj): Belongs | null {
  const l = o.metadata.labels ?? {};
  const pool = l[LABELS.pool];
  const machine = l[LABELS.machine];
  if (o.kind === 'Namespace') {
    const of = clusterOfNamespace(o.metadata.name);
    // A name alone is not proof: somebody may have a namespace "cloister-something" of their own.
    const cluster = l[LABELS.cluster] ?? (l[MANAGED] === 'cloister' && of ? of.cluster : undefined);
    if (!cluster) return null;
    return {
      cluster,
      text:
        of?.part === 'nodes'
          ? 'Its nodes run in this namespace. Everything in it is made by Cloister: change the node pools, not the objects.'
          : 'Its control plane, its etcd, its keys and its snapshots are in this namespace. Deleting it destroys the hosted cluster.',
    };
  }
  const cluster = l[LABELS.cluster];
  if (!cluster) return null;
  if (o.kind === 'VirtualMachine') return { cluster, pool, machine, text: 'This virtual machine is one of its nodes. Change it through its node pool: Cloister replaces nodes instead of repairing them by hand.' };
  const role = l[LABELS.role] ?? '';
  return { cluster, pool, machine, text: ROLE_TEXT[role] ?? 'Cloister made it for this cluster.' };
}
