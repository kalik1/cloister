/* Events: what Kubernetes and Cloister recorded about this cluster here. Those inside it are in Workloads. */

import React from 'react';
import { useCloister } from '../../api/context';
import { useClusterEvents } from '../../api/podData';
import { namespacesOf } from '../../model/names';
import { clusterHref, hrefFor } from '../../shell/nav';
import { EventTable } from '../../ui/EventTable';
import { LinkAction, Notice, Panel } from '../../ui/kit';
import type { TabProps } from '.';

export function EventsTab({ c }: TabProps) {
  const v = useCloister();
  const name = c.metadata.name;
  const ns = namespacesOf(c);
  const ev = useClusterEvents(name, ns.cp, ns.nodes);
  return (
    <>
      {ev.error && (
        <Notice tone="warn" title="Some events could not be read">
          {ev.error}
        </Notice>
      )}
      {ev.denied ? (
        <Notice tone="warn" icon="mdi:lock-outline" title="Your role cannot read the events of this cluster">
          Ask an administrator of this cluster for the cloister-viewer role.
        </Notice>
      ) : (
        <Panel
          title="Around the cluster"
          dense
          actions={
            <>
              <LinkAction to={clusterHref(name, 'workloads', 'events')}>Events inside it</LinkAction>
              <LinkAction to={hrefFor('activity')}>What you did</LinkAction>
            </>
          }
        >
          <EventTable events={ev.items} loaded={ev.loaded} now={v.now} onReload={ev.reload} />
        </Panel>
      )}
    </>
  );
}
