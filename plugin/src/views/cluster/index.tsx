/*
 * A hosted cluster's page: the band with its large plan, its state in
 * words and what can be done, then the tabs. Upgrade and edit are pages of
 * their own under it, with the band's short form.
 */

import Box from '@mui/material/Box';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import React from 'react';
import { Link as RouterLink } from 'react-router-dom';
import { useCloister, useHostedCluster } from '../../api/context';
import { HostedCluster, NodePool } from '../../model/types';
import { ListProblem, Loading } from '../../shell/Gate';
import { clusterHref, hrefFor } from '../../shell/nav';
import { Empty, LinkAction, Mono, Page, Panel } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import { OpenByName } from '../clusters/OpenByName';
import { AccessTab } from './AccessTab';
import { BackupsTab } from './BackupsTab';
import { ClusterBand } from './ClusterBand';
import { ControlPlaneTab } from './ControlPlaneTab';
import { EditPage } from './EditPage';
import { EventsTab } from './EventsTab';
import { NetworkingTab } from './NetworkingTab';
import { NodesTab } from './NodesTab';
import { SummaryTab } from './SummaryTab';
import { partOf, TabId, TABS } from './tabs';
import { UpgradePage } from './UpgradePage';
import { WorkloadsTab } from './WorkloadsTab';
import { YamlTab } from './YamlTab';

/** What every tab gets: the cluster, its pools, and the last part of the URL. */
export interface TabProps {
  c: HostedCluster;
  pools: NodePool[];
  item?: string;
  query: URLSearchParams;
}

const BODIES: Record<TabId, React.ComponentType<TabProps>> = {
  summary: SummaryTab,
  nodes: NodesTab,
  workloads: WorkloadsTab,
  'control-plane': ControlPlaneTab,
  backups: BackupsTab,
  networking: NetworkingTab,
  access: AccessTab,
  events: EventsTab,
  yaml: YamlTab,
};

function NotThere({ name }: { name: string }) {
  const v = useCloister();
  return (
    <Page>
      {v.clusters.forbidden ? <OpenByName /> : <ListProblem list={v.clusters} what="the hosted clusters" />}
      {(v.clusters.forbidden || !v.clusters.error) && (
        <Panel dense>
          <Empty icon="mdi:select-group" title={v.clusters.forbidden ? `Cluster ${name} cannot be read` : `There is no cluster ${name}`} action={<LinkAction to={hrefFor('clusters')}>All clusters</LinkAction>}>
            {v.clusters.forbidden ? (
              <>
                It does not exist, or your role has no access to it. Whoever runs it can add you to its access list (<Mono>spec.access</Mono>).
              </>
            ) : (
              'It was deleted, or its name is written in another way.'
            )}
          </Empty>
        </Panel>
      )}
    </Page>
  );
}

export function ClusterPage({ name, tab, item, query }: { name: string; tab?: string; item?: string; query: URLSearchParams }) {
  const t = useTokens();
  const v = useCloister();
  const { cluster: c, pools, loading } = useHostedCluster(name);
  // A role that cannot list reads a cluster by its name; the page is how it gets there from a link.
  const forbidden = v.clusters.forbidden;
  const { names, add } = v.known;
  const unknown = forbidden && !names.includes(name);
  React.useEffect(() => {
    if (unknown) add(name);
  }, [unknown, name, add]);
  if (loading || (unknown && !c)) return <Loading label={`Reading ${name}…`} />;
  if (!c) return <NotThere name={name} />;
  const part = partOf(tab);
  if (part === 'upgrade') return <UpgradePage c={c} pools={pools} />;
  if (part === 'edit') return <EditPage c={c} />;
  const Body = BODIES[part];
  return (
    <Page>
      <ClusterBand c={c} pools={pools} />
      <Box sx={{ borderBottom: `1px solid ${t.rule}` }}>
        <Tabs value={part} variant="scrollable" allowScrollButtonsMobile aria-label="Parts of the cluster" sx={{ minHeight: 40, '& .MuiTab-root': { textTransform: 'none', minHeight: 40, fontSize: t.type.body, fontWeight: 600 } }}>
          {TABS.map(x => (
            <Tab key={x.id} value={x.id} label={x.label} component={RouterLink as any} {...({ to: clusterHref(name, x.id) } as any)} id={`cluster-tab-${x.id}`} aria-controls="cluster-tab-panel" />
          ))}
        </Tabs>
      </Box>
      <Box role="tabpanel" id="cluster-tab-panel" aria-labelledby={`cluster-tab-${part}`} sx={{ display: 'flex', flexDirection: 'column', gap: 2, minWidth: 0 }}>
        <Body key={`${name}/${part}`} c={c} pools={pools} item={item} query={query} />
      </Box>
    </Page>
  );
}
