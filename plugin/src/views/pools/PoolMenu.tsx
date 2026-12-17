/* Everything that can be done to a pool, behind one button. */

import React from 'react';
import { useCloister } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { scaleRefusal } from '../../model/poolSpec';
import { NodePool } from '../../model/types';
import { hrefFor, poolHref, useNav } from '../../shell/nav';
import { ActionMenu } from './ActionMenu';
import { autoscalePool, clusterOf, deletePool, pausePool, poolReason, rotatePool, scalePool, upgradePool } from './actions';

export function PoolMenu({ pool, button }: { pool: NodePool; button?: boolean }) {
  const v = useCloister();
  const nav = useNav();
  const no = poolReason(pool, useClusterRights(pool.spec.clusterName));
  const paused = pool.spec.paused ? 'It is paused: resume it first' : null;
  const name = pool.metadata.name;
  return (
    <ActionMenu
      name={name}
      button={button}
      entries={[
        { icon: 'mdi:pencil-outline', label: 'Edit', run: () => nav.push(poolHref(pool.spec.clusterName, name, 'edit')), off: no },
        { icon: 'mdi:plus-minus-variant', label: 'Scale', run: () => scalePool(v, pool), off: no ?? scaleRefusal(pool) },
        { icon: 'mdi:chart-timeline-variant', label: 'Autoscaling', run: () => autoscalePool(v, pool), off: no ?? paused },
        { icon: 'mdi:arrow-up-bold-circle-outline', label: 'Change the version', run: () => upgradePool(v, pool), off: no ?? paused ?? (clusterOf(v, pool) ? null : 'Its cluster cannot be read') },
        { icon: 'mdi:autorenew', label: 'Replace every node', run: () => rotatePool(v, pool), off: no ?? paused },
        { icon: pool.spec.paused ? 'mdi:play' : 'mdi:pause', label: pool.spec.paused ? 'Resume' : 'Pause', run: () => pausePool(v, pool), off: no },
        null,
        // On the pool's own page there is nothing left to see: back to the list. Elsewhere (a cluster's page) stay.
        { icon: 'mdi:trash-can-outline', label: 'Delete', run: () => deletePool(v, pool, () => nav.view === 'pools' && !!nav.a && nav.push(hrefFor('pools'))), off: no, danger: true },
      ]}
    />
  );
}
