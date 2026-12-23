/*
 * What can be done to a hosted cluster as a whole, each through the change
 * preview: pause and resume, deletion protection, a snapshot now, delete.
 * The reason a control is off is worded here once, for the page, the cards
 * and the menus.
 */

import React from 'react';
import { ClusterRights } from '../../api/permissions';
import { count, listWords } from '../../model/format';
import { withHeadlamp } from '../../model/headlamp';
import { namespacesOf, titleOf } from '../../model/names';
import { restoreRuns } from '../../model/restore';
import { Host, HostedCluster, NodePool } from '../../model/types';
import { ANNOTATIONS } from '../../model/types';
import { previewChange } from '../../ui/ChangeDialog';
import { Mono } from '../../ui/kit';

export const EDIT_REASON = 'Your role cannot change this cluster (cloister-admin, or an admin of this cluster)';
export const DELETE_REASON = 'Your role cannot delete this cluster (cloister-admin)';
export const DELETING_REASON = 'It is being deleted';

/** Why changing the cluster is off, or null. */
export function editReason(c: HostedCluster, rights: Pick<ClusterRights, 'edit'>): string | null {
  if (c.metadata.deletionTimestamp) return DELETING_REASON;
  return rights.edit === false ? EDIT_REASON : null;
}

/** Why a snapshot cannot be taken now, or null. */
export function snapshotReason(c: HostedCluster, rights: Pick<ClusterRights, 'ask'>): string | null {
  if (c.metadata.deletionTimestamp) return DELETING_REASON;
  if (rights.ask === false) return 'Your role cannot take snapshots of this cluster (cloister-operator)';
  if (c.spec.paused) return 'The cluster is paused: resume it first';
  if (restoreRuns(c)) return 'A snapshot is being restored now';
  if (c.status?.etcd?.lastSnapshot?.result === 'Running') return 'A snapshot is being taken now';
  if (!c.status?.etcd?.ready) return 'etcd is not ready';
  return null;
}

const copy = (c: HostedCluster): HostedCluster => JSON.parse(JSON.stringify(c));
const target = (c: HostedCluster) => ({ kind: 'HostedCluster', name: c.metadata.name });

export function setPaused(c: HostedCluster, paused: boolean) {
  const after = copy(c);
  if (paused) after.spec.paused = true;
  else delete after.spec.paused;
  const title = titleOf(c);
  return previewChange({
    title: `${paused ? 'Pause' : 'Resume'} ${title}`,
    op: 'update',
    before: c,
    after,
    action: paused ? 'Pause' : 'Resume',
    consequences: paused
      ? ['What runs keeps running: the API server, the nodes, the workloads.', 'Cloister stops changing it: no repairs, no scaling, no upgrade, no snapshots, until you resume it.', 'A node that breaks while it is paused is not replaced.']
      : ['Cloister catches up with everything that was asked while it was paused, and repairs what broke.'],
    until: paused ? { type: 'phase', ...target(c), done: ['Paused'], failed: [] } : undefined,
    untilFrom: paused ? undefined : r => ({ type: 'phase', ...target(c), done: ['Ready'], failed: ['Failed'], generation: r.metadata.generation }),
  });
}

export function setProtection(c: HostedCluster, on: boolean) {
  const after = copy(c);
  if (on) after.spec.deletionProtection = true;
  else delete after.spec.deletionProtection;
  return previewChange({
    title: `${on ? 'Protect' : 'Stop protecting'} ${titleOf(c)} from deletion`,
    op: 'update',
    before: c,
    after,
    action: on ? 'Protect' : 'Stop protecting',
    consequences: [on ? 'Deleting the cluster is refused, from here and from kubectl, until you turn this off.' : 'The cluster can be deleted again by anyone whose role allows it.'],
  });
}

export function setHeadlamp(c: HostedCluster, on: boolean) {
  return previewChange({
    title: on ? `List ${titleOf(c)} in Headlamp` : `Take ${titleOf(c)} off Headlamp's list of clusters`,
    op: 'update',
    before: c,
    after: withHeadlamp(c, on),
    action: on ? 'List it' : 'Take it off',
    consequences: on
      ? [
          `Headlamp shows it in its own list of clusters, as ${c.metadata.name}, to everybody who opens Headlamp.`,
          'Nobody gets rights by it. Headlamp is given no credential: each person signs in to it with their token of this cluster, and does in it what their role here allows.',
        ]
      : ["It leaves Headlamp's list within a minute. It stays here, and nobody loses a right."],
  });
}

export function snapshotNow(c: HostedCluster) {
  const after = copy(c);
  const asked = new Date().toISOString();
  after.metadata.annotations = { ...after.metadata.annotations, [ANNOTATIONS.snapshotNow]: asked };
  return previewChange({
    title: `Take an etcd snapshot of ${titleOf(c)} now`,
    op: 'update',
    before: c,
    after,
    action: 'Take the snapshot',
    consequences: [
      'It holds every object of the hosted cluster: Deployments, Secrets, ConfigMaps, custom resources. It does not hold the data of its volumes.',
      `It is kept on a volume in ${namespacesOf(c).cp}${c.spec.etcd?.snapshots?.enabled || c.status?.etcd?.snapshots?.length ? '' : `, made now (${c.spec.etcd?.snapshots?.size ?? '5Gi'})`}. The last ${c.spec.etcd?.snapshots?.keep ?? 8} are kept.`,
    ],
    until: { type: 'run', ...target(c), path: 'status.etcd.lastSnapshot', stamp: 'time', before: c.status?.etcd?.lastSnapshot?.time },
  });
}

/** What deleting a cluster takes away, one line each. */
export function deletionLosses(c: HostedCluster, pools: NodePool[], hosts: Host[]): React.ReactNode[] {
  const ns = namespacesOf(c);
  const machines = pools.flatMap(p => p.status?.machines ?? []);
  const vms = machines.filter(m => m.workload?.startsWith('VirtualMachine/')).length;
  const pods = machines.filter(m => m.workload?.startsWith('Pod/')).length;
  const metal = hosts.filter(h => h.status?.claimedBy?.cluster === c.metadata.name);
  const gone = [vms ? count(vms, 'virtual machine') : '', pods ? count(pods, 'node pod') : ''].filter(Boolean);
  const out: React.ReactNode[] = [
    'Everything that runs in it stops, and every object in it is gone: Deployments, Secrets, volumes claimed on its nodes.',
    <>
      Its control plane, its etcd, its certificates and its etcd snapshots are deleted with the namespace <Mono>{ns.cp}</Mono>.
    </>,
  ];
  if (gone.length) out.push(`${listWords(gone)} ${vms + pods === 1 ? 'is' : 'are'} deleted with ${vms + pods === 1 ? 'its disk' : 'their disks'}.`);
  if (metal.length)
    out.push(
      `${count(metal.length, 'physical machine')} (${listWords(metal.map(h => h.metadata.name))}) ${metal.length === 1 ? 'is' : 'are'} released. Start ${metal.length === 1 ? 'it' : 'them'} from the Cloister media to wipe ${metal.length === 1 ? 'it' : 'them'} and use ${metal.length === 1 ? 'it' : 'them'} again.`
    );
  out.push('Kubeconfigs given out for it stop working.', 'This cannot be undone.');
  return out;
}

export function deleteCluster(c: HostedCluster, pools: NodePool[], hosts: Host[], onDone?: () => void) {
  const name = c.metadata.name;
  return previewChange({
    title: `Delete ${titleOf(c)}`,
    op: 'delete',
    before: c,
    danger: true,
    action: 'Delete cluster',
    typeToConfirm: name,
    warning: 'The cluster and everything in it are deleted.',
    consequences: deletionLosses(c, pools, hosts),
    until: { type: 'gone', ...target(c) },
    onDone,
  });
}

/** Why "Delete cluster" is off, or null. Protection is the cluster's own word: it is turned off first, on purpose. */
export function deleteReason(c: HostedCluster, rights: Pick<ClusterRights, 'remove'>): string | null {
  if (c.metadata.deletionTimestamp) return DELETING_REASON;
  if (rights.remove === false) return DELETE_REASON;
  return c.spec.deletionProtection ? 'It is protected from deletion: stop protecting it first' : null;
}
