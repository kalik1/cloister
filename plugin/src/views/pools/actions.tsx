/*
 * What can be done to a pool, each in its dialog and through the change
 * preview: scale, autoscaling, upgrade, pause, replace all nodes, delete,
 * and replace or remove one node. Used by the pool's page, the list and the cluster's
 * Nodes tab. `v` is the data of useCloister(), read when the button is
 * pressed.
 */

import React from 'react';
import { CloisterData } from '../../api/context';
import { ClusterRights } from '../../api/permissions';
import { count, listWords } from '../../model/format';
import { effectLines, rolloutWords, rotated, withMachineAsk, withPaused } from '../../model/poolSpec';
import { MachineStatus, NodePool, NodeProvider } from '../../model/types';
import { previewChange } from '../../ui/ChangeDialog';
import { openDialog } from '../../ui/dialogs';
import { AutoscalingDialog, ScaleDialog, UpgradePoolDialog } from './dialogs';

export const POOL_REASON = 'Your role cannot change the pools of this cluster (cloister-operator, or an admin of this cluster)';

/** Why changing the pool is off, or null. */
export function poolReason(p: NodePool, rights: Pick<ClusterRights, 'pools'>): string | null {
  if (p.metadata.deletionTimestamp) return 'It is being deleted';
  return rights.pools === false ? POOL_REASON : null;
}

export const poolTarget = (p: NodePool) => ({ kind: 'NodePool', namespace: p.metadata.namespace, name: p.metadata.name });
export const providerOf = (v: Pick<CloisterData, 'providers'>, p: NodePool): NodeProvider | undefined => v.providers.items.find(x => x.metadata.name === p.spec.provider);
export const clusterOf = (v: Pick<CloisterData, 'clusters'>, p: NodePool) => v.clusters.items.find(c => c.metadata.name === p.spec.clusterName) ?? null;

/** The change preview of an edited pool, with what the edit does to its nodes. */
export function previewPool(before: NodePool, after: NodePool, o: { title: string; action: string; onDone?: () => void; lines?: React.ReactNode[] }) {
  return previewChange({
    title: o.title,
    op: 'update',
    before,
    after,
    action: o.action,
    consequences: o.lines ?? effectLines(before, after),
    untilFrom: r => ({ type: 'phase', ...poolTarget(before), done: after.spec.paused ? ['Paused'] : ['Ready'], failed: ['Blocked'], warn: ['Degraded'], generation: r.metadata.generation }),
    onDone: o.onDone,
  });
}

export function scalePool(v: CloisterData, p: NodePool) {
  openDialog(close => <ScaleDialog pool={p} provider={providerOf(v, p)} hosts={v.hosts.items} onClose={close} />);
}

export function autoscalePool(v: CloisterData, p: NodePool) {
  openDialog(close => <AutoscalingDialog pool={p} provider={providerOf(v, p)} onClose={close} />);
}

export function upgradePool(v: CloisterData, p: NodePool) {
  const c = clusterOf(v, p);
  if (c) openDialog(close => <UpgradePoolDialog pool={p} cluster={c} offered={v.config?.status?.kubernetesVersions ?? []} onClose={close} />);
}

export function pausePool(_v: CloisterData, p: NodePool) {
  const on = !p.spec.paused;
  return previewPool(p, withPaused(p, on), {
    title: `${on ? 'Pause' : 'Resume'} the pool ${p.metadata.name}`,
    action: on ? 'Pause' : 'Resume',
    lines: on
      ? ['Its nodes keep running, with their workloads.', 'Cloister stops changing it: no scaling, no upgrade, and a node that breaks is not replaced.']
      : ['Cloister catches up with what changed while it was paused: nodes may be added, removed or replaced.'],
  });
}

export function rotatePool(_v: CloisterData, p: NodePool) {
  const n = p.status?.replicas ?? p.spec.replicas ?? 1;
  return previewPool(p, rotated(p, Date.now()), {
    title: `Replace every node of ${p.metadata.name}`,
    action: 'Replace the nodes',
    lines: [
      `${count(n, 'node is', 'nodes are')} replaced by new ${n === 1 ? 'one' : 'ones'} with the same settings: ${rolloutWords(p.spec.rollout, n)}`,
      'What pods keep on the disk of a node (emptyDir, hostPath, local volumes) goes with it.',
    ],
  });
}

/** What deleting a pool takes away, one line each. */
export function poolLosses(v: Pick<CloisterData, 'pools' | 'hosts'>, p: NodePool): string[] {
  const n = p.status?.machines?.length ?? p.status?.replicas ?? 0;
  const out = [n ? `${count(n, 'node is', 'nodes are')} drained and deleted, with what is on ${n === 1 ? 'its disk' : 'their disks'} (emptyDir, hostPath and local volumes).` : 'It has no nodes: only its settings go.'];
  const others = v.pools.items.filter(x => x.spec.clusterName === p.spec.clusterName && x.metadata.name !== p.metadata.name).map(x => x.metadata.name);
  if (n) out.push(others.length ? `Its pods move to the other pools (${listWords(others)}) if there is room.` : 'It is the last pool of the cluster: its pods have nowhere to run until you add another.');
  const hosts = v.hosts.items.filter(h => h.status?.claimedBy?.cluster === p.spec.clusterName && h.status.claimedBy.pool === p.metadata.name).map(h => h.metadata.name);
  if (hosts.length === 1) out.push(`The physical machine ${hosts[0]} is released: it boots the media again, and its disk is erased, before another cluster can use it.`);
  else if (hosts.length) out.push(`${hosts.length} physical machines (${listWords(hosts)}) are released: they boot the media again, and their disks are erased, before another cluster can use them.`);
  return out;
}

export function deletePool(v: CloisterData, p: NodePool, onDone?: () => void) {
  return previewChange({
    title: `Delete the pool ${p.metadata.name}`,
    op: 'delete',
    before: p,
    danger: true,
    action: 'Delete pool',
    typeToConfirm: p.metadata.name,
    consequences: poolLosses(v, p),
    until: { type: 'gone', ...poolTarget(p) },
    onDone,
  });
}

/** Asks for one node to be replaced. The controller checks that the machine is the pool's; a refusal is an event of the pool. */
export function replaceNode(p: NodePool, m: MachineStatus) {
  const name = m.nodeName ?? m.name;
  return previewChange({
    title: `Replace the node ${name}`,
    op: 'update',
    before: p,
    after: withMachineAsk(p, 'replace', m.name),
    danger: true,
    action: 'Replace the node',
    note: 'Cloister drains the node, deletes its machine and takes the annotation away; the pool makes another.',
    consequences: [
      'Its pods move to the other nodes, then it is deleted with its disk. A new node takes its place.',
      'The old node leaves before the new one is there: until then the pool has one node less.',
      ...(m.workload?.startsWith('Host/') ? ['The physical machine is released; the pool takes a free host of the inventory.'] : []),
    ],
  });
}

/** Asks for one node to go: the pool gets smaller by one. */
export function removeNode(p: NodePool, m: MachineStatus) {
  const name = m.nodeName ?? m.name;
  const n = p.spec.replicas ?? 1;
  return previewChange({
    title: `Remove the node ${name}`,
    op: 'update',
    before: p,
    after: withMachineAsk(p, 'remove', m.name),
    danger: true,
    action: 'Remove the node',
    note: 'Cloister drains the node, deletes its machine, sets the new number of nodes and takes the annotation away.',
    consequences: [`The pool goes from ${count(n, 'node')} to ${n - 1}. This node is the one that leaves: its pods move to the others first.`, 'What is on its disk goes with it (emptyDir, hostPath and local volumes).'],
    until: { type: 'field', ...poolTarget(p), path: 'spec.replicas', value: n - 1, failed: ['Blocked'] },
  });
}
