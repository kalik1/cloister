/* The actions of a host behind one button; an entry that is off says why. */

import React from 'react';
import { useCloister } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { hostReasons, PowerAction } from '../../model/hosts';
import { Host } from '../../model/types';
import { hostHref, hrefFor, useNav } from '../../shell/nav';
import { ActionMenu } from '../pools/ActionMenu';
import { POOL_REASON } from '../pools/actions';
import { approveHost, deleteHost, HOST_REASON, power, POWER_ACTIONS, powerTitle, releaseHost, setMaintenance } from './actions';

const POWER_ICON: Record<PowerAction, string> = { on: 'mdi:power', off: 'mdi:power-off', reset: 'mdi:restart', 'boot-media': 'mdi:disc-player' };

export function HostMenu({ host, button }: { host: Host; button?: boolean }) {
  const v = useCloister();
  const nav = useNav();
  const rights = useClusterRights(host.status?.claimedBy?.cluster ?? '');
  const why = hostReasons(host);
  const no = v.permissions.manageHosts === false ? HOST_REASON : null;
  const releaseOff = why.release ?? (rights.pools === false ? POOL_REASON : null);
  return (
    <ActionMenu
      name={host.metadata.name}
      button={button}
      entries={[
        { icon: 'mdi:check-decagram-outline', label: 'Approve', run: () => approveHost(host), off: no ?? why.approve },
        { icon: 'mdi:pencil-outline', label: 'Edit', run: () => nav.push(hostHref(host.metadata.name, 'edit')), off: no },
        { icon: 'mdi:wrench-outline', label: host.spec?.maintenance ? 'End maintenance' : 'Start maintenance', run: () => setMaintenance(host, !host.spec?.maintenance), off: no },
        { icon: 'mdi:exit-run', label: 'Release from its pool', run: () => releaseHost(v, host), off: no ?? releaseOff },
        null,
        ...POWER_ACTIONS.map(a => ({ icon: POWER_ICON[a], label: powerTitle(a), run: () => power(host, a), off: no ?? why.power })),
        null,
        { icon: 'mdi:trash-can-outline', label: 'Delete', run: () => deleteHost(host, () => nav.a === 'host' && nav.push(hrefFor('hosts'))), off: no ?? why.remove, danger: true },
      ]}
    />
  );
}
