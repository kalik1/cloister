/*
 * Overview: every hosted cluster as its plan on the band, with the verdict
 * in a sentence; below, what needs attention with its fix, hosts waiting
 * for approval, what the clusters take here, and the engine. Without any
 * cluster it is the first-run guide.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { useAttention } from '../../api/derived';
import { ListProblem, Loading } from '../../shell/Gate';
import { Columns, Page } from '../../ui/kit';
import { OpenByName } from '../clusters/OpenByName';
import { AttentionPanel } from './AttentionPanel';
import { ClustersBand } from './ClustersBand';
import { EnginePanel } from './EnginePanel';
import { FirstRun } from './FirstRun';
import { TakenPanel } from './TakenPanel';
import { WaitingHosts } from './WaitingHosts';

export default function OverviewView() {
  const v = useCloister();
  const found = useAttention();
  if (!v.clusters.loaded) return <Loading label="Reading the hosted clusters…" />;
  const none = !v.clusters.items.length;
  return (
    <Page>
      {v.clusters.forbidden ? <OpenByName /> : <ListProblem list={v.clusters} what="the hosted clusters" />}
      {none && !v.clusters.error ? <FirstRun /> : !none && <ClustersBand attention={found} />}
      <Box sx={{ display: 'grid', gridTemplateColumns: { xs: 'minmax(0, 1fr)', lg: 'minmax(0, 3fr) minmax(0, 2fr)' }, gap: 2, alignItems: 'start' }}>
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 2, minWidth: 0 }}>
          {(!none || found.length > 0) && <AttentionPanel items={found} title="Needs attention" />}
          <WaitingHosts />
        </Box>
        <Columns min={300}>
          {!none && <TakenPanel />}
          <EnginePanel />
        </Columns>
      </Box>
    </Page>
  );
}
