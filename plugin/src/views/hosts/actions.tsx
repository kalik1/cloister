/*
 * What can be done to a host, each through the change preview: approve
 * (with the disk to erase named and agreed to), maintenance, release from
 * its pool in two ways, power, delete.
 */

import React from 'react';
import { CloisterData } from '../../api/context';
import { count } from '../../model/format';
import { POWER_ANNOTATION, PowerAction } from '../../model/hosts';
import { withMachineAsk } from '../../model/poolSpec';
import { Host, NodePool } from '../../model/types';
import { previewChange } from '../../ui/ChangeDialog';
import { openDialog } from '../../ui/dialogs';
import { ApproveDialog, ReleaseDialog } from './dialogs';

export const HOST_REASON = 'Your role cannot change hosts (cloister-admin)';

const changed = (h: Host, spec: Partial<NonNullable<Host['spec']>>): Host => ({ ...h, spec: { ...h.spec, ...spec } });

export const approveHost = (h: Host) => openDialog(close => <ApproveDialog host={h} onClose={close} />);

export function setMaintenance(h: Host, on: boolean) {
  const used = h.status?.claimedBy;
  return previewChange({
    title: `${on ? 'Put' : 'Take'} ${h.metadata.name} ${on ? 'in' : 'out of'} maintenance`,
    op: 'update',
    before: h,
    after: changed(h, { maintenance: on }),
    action: on ? 'Start maintenance' : 'End maintenance',
    consequences: on
      ? ['No pool takes it.', used ? `It stays a node of ${used.cluster} until you release it: nothing is drained.` : 'It is free to open, turn off or change.']
      : ['Pools can take it again.'],
  });
}

export interface Claim {
  pool: NodePool;
  /** The Machine behind the host. */
  machine: string;
}

/** The pool and the machine a claimed host serves; null when none does, or the pool cannot be read. */
export function claimOf(v: Pick<CloisterData, 'pools'>, h: Host): Claim | null {
  const c = h.status?.claimedBy;
  const pool = c && v.pools.items.find(p => p.spec.clusterName === c.cluster && p.metadata.name === c.pool);
  if (!c || !pool) return null;
  // The pool's status ties the host to its Machine; the claim names the infrastructure object, mostly the same.
  const m = pool.status?.machines?.find(x => x.workload === `Host/${h.metadata.namespace}/${h.metadata.name}`);
  return { pool, machine: m?.name ?? c.machine };
}

export const releaseHost = (v: CloisterData, h: Host) => openDialog(close => <ReleaseDialog host={h} claim={claimOf(v, h)} onClose={close} />);

/** Previews the release: the pool shrinks by one, or takes another host while this one is in maintenance. */
export function release(h: Host, { pool, machine }: Claim, how: 'smaller' | 'another') {
  const n = pool.spec.replicas ?? 1;
  const after = [
    h.spec?.bmc ? 'Cloister then boots it from its media, erases the disk and makes it available again.' : 'It has no management controller (BMC): somebody has to boot it from a valid Cloister media. That erases the disk and makes it available again.',
    'Until then the old system stays on its disk.',
  ];
  return previewChange({
    title: `Release ${h.metadata.name}`,
    op: 'update',
    before: pool,
    after: withMachineAsk(pool, how === 'smaller' ? 'remove' : 'replace', machine),
    others: how === 'another' && !h.spec?.maintenance ? [{ op: 'update', before: h, after: changed(h, { maintenance: true }), when: 'before' }] : undefined,
    danger: true,
    action: 'Release the host',
    note: 'Cloister drains the node, deletes its machine and takes the annotation away.',
    consequences: [
      'Its pods move to the other nodes, then it leaves the cluster.',
      ...(how === 'smaller'
        ? [`The pool ${pool.metadata.name} goes from ${count(n, 'node')} to ${n - 1}.`]
        : ['The pool takes another free host in its place, or waits for one.', 'This one goes into maintenance, so that the pool does not take it again: end the maintenance when you want it back.']),
      ...after,
    ],
    until: { type: 'phase', kind: 'Host', namespace: h.metadata.namespace, name: h.metadata.name, done: ['Releasing', 'Available', 'Maintenance', 'Discovered'], failed: ['Failed'] },
  });
}

const POWER: Record<PowerAction, { title: string; action: string; lines: string[]; danger?: boolean }> = {
  on: { title: 'Turn on', action: 'Turn on', lines: ['The machine starts from its usual disk.'] },
  off: { title: 'Turn off', action: 'Turn off', danger: true, lines: ['The power is cut at once: nothing is shut down first.'] },
  reset: { title: 'Restart', action: 'Restart', danger: true, lines: ['A hard reset: nothing is shut down first.'] },
  'boot-media': { title: 'Boot the Cloister media', action: 'Boot the media', danger: true, lines: ['The machine restarts now and starts from the Cloister media once.', 'A host that waits to be cleaned is erased by it.'] },
};

export const POWER_ACTIONS = Object.keys(POWER) as PowerAction[];
export const powerTitle = (a: PowerAction) => POWER[a].title;

export function power(h: Host, a: PowerAction) {
  const p = POWER[a];
  const used = h.status?.claimedBy;
  return previewChange({
    title: `${p.title}: ${h.metadata.name}`,
    op: 'update',
    before: h,
    after: { ...h, metadata: { ...h.metadata, annotations: { ...h.metadata.annotations, [POWER_ANNOTATION]: a } } },
    danger: p.danger,
    action: p.action,
    note: 'Cloister does it through the management controller (BMC), once, then takes the annotation away.',
    consequences: [...p.lines, ...(used && a !== 'on' ? [`It is a node of ${used.cluster}: what runs on it stops.`] : [])],
  });
}

export function deleteHost(h: Host, onDone?: () => void) {
  return previewChange({
    title: `Delete ${h.metadata.name}`,
    op: 'delete',
    before: h,
    danger: true,
    action: 'Delete host',
    typeToConfirm: h.metadata.name,
    consequences: ['Cloister forgets the machine and its settings. Nothing on its disks is touched.', 'If it boots a valid Cloister media again, it comes back and waits for approval.'],
    until: { type: 'gone', kind: 'Host', namespace: h.metadata.namespace, name: h.metadata.name },
    onDone,
  });
}
