/*
 * The hosted clusters, as plans on the band or as a table (remembered in
 * the browser), with one filter for both; a cluster's own page when the
 * URL names one.
 */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import MenuItem from '@mui/material/MenuItem';
import TextField from '@mui/material/TextField';
import ToggleButton from '@mui/material/ToggleButton';
import ToggleButtonGroup from '@mui/material/ToggleButtonGroup';
import React from 'react';
import { useCloister } from '../../api/context';
import { titleOf } from '../../model/names';
import { clusterPhase, Tone } from '../../model/phase';
import { HostedCluster } from '../../model/types';
import { currentVersion, minorOf } from '../../model/version';
import { ListProblem, Loading } from '../../shell/Gate';
import { createClusterHref, ViewProps } from '../../shell/nav';
import { useSettings } from '../../shell/settings';
import { Action, Band, Empty, LinkAction, Page, Panel, Toolbar } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import { ClusterPage } from '../cluster';
import { ClusterTable } from './ClusterTable';
import { OpenByName } from './OpenByName';
import { PlanCard } from './PlanCard';
import { createReason } from './reasons';
import { WallLegend } from './WallLegend';

type StateFilter = '' | 'ready' | 'changing' | 'attention' | 'off';
const STATE_TONES: Record<Exclude<StateFilter, ''>, Tone[]> = { ready: ['ok'], changing: ['move'], attention: ['warn', 'err'], off: ['idle'] };

/** Clusters whose words, state and version match. */
export function filterClusters(list: HostedCluster[], q: string, state: StateFilter, minor: string): HostedCluster[] {
  const words = q.trim().toLowerCase().split(/\s+/).filter(Boolean);
  return list.filter(c => {
    const text = [c.metadata.name, c.spec.displayName, c.spec.description, currentVersion(c), c.status?.endpoint, ...Object.entries(c.metadata.labels ?? {}).map(([k, v]) => `${k}=${v}`)].join(' ').toLowerCase();
    return words.every(w => text.includes(w)) && (!state || STATE_TONES[state].includes(clusterPhase(c).tone)) && (!minor || minorOf(currentVersion(c)) === minor);
  });
}

function ClusterList() {
  const t = useTokens();
  const v = useCloister();
  const [settings, update] = useSettings();
  const [q, setQ] = React.useState('');
  const [state, setState] = React.useState<StateFilter>('');
  const [minor, setMinor] = React.useState('');
  const all = v.clusters.items;
  const minors = [...new Set(all.map(c => minorOf(currentVersion(c))))].filter(Boolean).sort((a, b) => b.localeCompare(a, undefined, { numeric: true }));
  const shown = filterClusters(all, q, state, minor).sort((a, b) => titleOf(a).localeCompare(titleOf(b), undefined, { numeric: true }));
  if (!v.clusters.loaded) return <Loading label="Reading the hosted clusters…" />;
  const none = (
    <Empty
      icon="mdi:select-group"
      title={all.length ? 'No cluster matches' : 'No hosted cluster yet'}
      action={
        all.length ? (
          <Action
            onClick={() => {
              setQ('');
              setState('');
              setMinor('');
            }}
          >
            Show them all
          </Action>
        ) : (
          <LinkAction to={createClusterHref()} variant="contained" icon="mdi:plus" reason={createReason(v.permissions)}>
            New cluster
          </LinkAction>
        )
      }
    >
      {all.length ? 'Change the words or the filters.' : 'A hosted cluster is a whole Kubernetes cluster that runs inside this one, behind its own wall.'}
    </Empty>
  );
  const filters = (
    <Toolbar sx={{ gap: 1.5, py: 1.25 }}>
      <TextField size="small" label="Filter" value={q} onChange={e => setQ(e.target.value)} inputProps={{ spellCheck: false }} sx={{ minWidth: 200 }} />
      <TextField select size="small" label="State" value={state} onChange={e => setState(e.target.value as StateFilter)} sx={{ minWidth: 170 }} SelectProps={{ displayEmpty: true }} InputLabelProps={{ shrink: true }}>
        <MenuItem value="">All</MenuItem>
        <MenuItem value="ready">Ready</MenuItem>
        <MenuItem value="changing">Changing</MenuItem>
        <MenuItem value="attention">Degraded or failed</MenuItem>
        <MenuItem value="off">Paused or waiting</MenuItem>
      </TextField>
      {minors.length > 1 && (
        <TextField select size="small" label="Version" value={minor} onChange={e => setMinor(e.target.value)} sx={{ minWidth: 110 }} SelectProps={{ displayEmpty: true }} InputLabelProps={{ shrink: true }}>
          <MenuItem value="">All</MenuItem>
          {minors.map(m => (
            <MenuItem key={m} value={m}>
              {m}
            </MenuItem>
          ))}
        </TextField>
      )}
      <Box sx={{ flex: 1 }} />
      <Box sx={{ fontSize: t.type.small, color: t.muted }}>{shown.length === all.length ? (all.length === 1 ? '1 cluster' : `${all.length} clusters`) : `${shown.length} of ${all.length}`}</Box>
      <ToggleButtonGroup exclusive size="small" value={settings.clusterLayout} onChange={(_e, x) => x && update({ clusterLayout: x })} aria-label="Show the clusters as">
        <ToggleButton value="cards" aria-label="Plans" title="Plans">
          <Icon icon="mdi:view-grid-outline" width={17} />
        </ToggleButton>
        <ToggleButton value="table" aria-label="Table" title="Table">
          <Icon icon="mdi:table" width={17} />
        </ToggleButton>
      </ToggleButtonGroup>
    </Toolbar>
  );
  return (
    <Page
      title="Clusters"
      subtitle="Kubernetes clusters that run inside this one."
      actions={
        <LinkAction to={createClusterHref()} variant="contained" icon="mdi:plus" reason={createReason(v.permissions)}>
          New cluster
        </LinkAction>
      }
    >
      {v.clusters.forbidden ? <OpenByName /> : <ListProblem list={v.clusters} what="the hosted clusters" />}
      {settings.clusterLayout === 'table' ? (
        <Panel dense>
          {filters}
          <ClusterTable clusters={shown} empty={none} />
        </Panel>
      ) : (
        <>
          <Panel dense>{filters}</Panel>
          {shown.length ? (
            <Band label="Plans of the clusters">
              <Box component="ul" aria-label="Clusters" sx={{ listStyle: 'none', m: 0, p: 0, display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(176px, 1fr))', gap: 2, justifyItems: 'center' }}>
                {shown.map(c => (
                  <li key={c.metadata.name}>
                    <PlanCard c={c} pools={v.pools.items.filter(p => p.spec.clusterName === c.metadata.name)} size={136} />
                  </li>
                ))}
              </Box>
              <Box sx={{ mt: 2, pt: 1.5, borderTop: `1px solid ${t.bandEdge}`, fontSize: t.type.small, color: t.bandMuted }}>
                <WallLegend levels={shown.map(c => c.status?.isolation)} />
              </Box>
            </Band>
          ) : (
            <Panel dense>{none}</Panel>
          )}
        </>
      )}
    </Page>
  );
}

export default function ClustersView({ a, b, c, query }: ViewProps) {
  return a ? <ClusterPage name={a} tab={b} item={c} query={query} /> : <ClusterList />;
}
