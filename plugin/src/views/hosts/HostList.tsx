/* The physical machines: those that wait for a person first, then the inventory. */

import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import React from 'react';
import { useCloister } from '../../api/context';
import { count } from '../../model/format';
import { byHand, diskWords, hardwareWords, hostAddress, hostCounts, installTarget, modelWords, ownLabels, waitsForApproval } from '../../model/hosts';
import { hostPhase, releasedFrom } from '../../model/phase';
import { Host } from '../../model/types';
import { ListProblem, Loading } from '../../shell/Gate';
import { clusterHref, hostHref, hrefFor, mediaHref, useNav } from '../../shell/nav';
import { Column, DataTable } from '../../ui/DataTable';
import { Action, Band, Empty, LinkAction, Mono, Notice, Page, Panel, RLink, Toolbar, When } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { bandPrimaryButton, tabular } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';
import { Pick } from '../pools/controls';
import { approveHost, HOST_REASON } from './actions';
import { HostMenu } from './HostMenu';

/** Why physical machines cannot be used now, with the way there; nothing when they can. */
export function MetalOff() {
  const v = useCloister();
  if (!v.config || v.config.spec?.metal?.enabled) return null;
  return (
    <Notice tone="warn" title="The metal service is off" action={<LinkAction to={hrefFor('settings', 'metal')}>Turn it on</LinkAction>}>
      It makes the boot media and talks to machines while they are installed. Nothing new can enrol until it is on.
    </Notice>
  );
}

function Waiting({ host }: { host: Host }) {
  const t = useTokens();
  const v = useCloister();
  const target = installTarget(host);
  const i = host.status?.inventory;
  return (
    <Box component="li" sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', md: 'minmax(0, 1fr) auto' }, gap: 1.5, py: 1.5, borderTop: `1px solid ${t.bandEdge}`, '&:first-of-type': { borderTop: 'none' } }}>
      <Box sx={{ minWidth: 0 }}>
        <Box sx={{ display: 'flex', gap: 1.5, alignItems: 'baseline', flexWrap: 'wrap' }}>
          <Box sx={{ fontWeight: 600, fontSize: t.type.section, '& a': { color: `${t.bandText} !important` } }}>
            <RLink to={hostHref(host.metadata.name)}>{host.metadata.name}</RLink>
          </Box>
          <span>{modelWords(host)}</span>
        </Box>
        <Box sx={{ color: t.bandMuted, fontSize: t.type.body }}>
          {hardwareWords(host)}
          {i?.serialNumber ? `. Serial number ${i.serialNumber}` : ''}
          {hostAddress(host) ? `. At ${hostAddress(host)}` : ''}
          {host.status?.bootMedia ? `. Booted ${host.status.bootMedia}` : ''}
        </Box>
        {releasedFrom(host) !== null && <Box sx={{ fontSize: t.type.small, mt: 0.5 }}>{host.status?.message || 'It ran a node before and was released.'}</Box>}
        <Box sx={{ fontSize: t.type.small, mt: 0.5 }}>{target.problem ?? (target.disk ? `It would erase ${target.disk.name} (${diskWords(target.disk)})${target.disk.hasData ? ', which holds data' : ''}.` : '')}</Box>
      </Box>
      <Box sx={{ display: 'flex', gap: 1, alignItems: 'center', color: t.bandText }}>
        <Action variant="contained" sx={bandPrimaryButton(t)} onClick={() => approveHost(host)} reason={v.permissions.manageHosts === false ? HOST_REASON : host.status?.inventory ? null : 'It has not told its hardware yet'}>
          {releasedFrom(host) === null ? 'Look and approve' : 'Approve again'}
        </Action>
      </Box>
    </Box>
  );
}

const FILTERS: { value: string; label: string; test: (h: Host) => boolean }[] = [
  { value: 'free', label: 'Free', test: h => h.status?.phase === 'Available' },
  { value: 'used', label: 'In a cluster', test: h => !!h.status?.claimedBy },
  { value: 'trouble', label: 'Need a look', test: h => ['Failed', 'Offline', 'Releasing'].includes(h.status?.phase ?? '') },
  { value: 'maintenance', label: 'In maintenance', test: h => !!h.spec?.maintenance },
];

export function HostList() {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const [q, setQ] = React.useState('');
  const [only, setOnly] = React.useState<string | undefined>();
  if (!v.hosts.loaded) return <Loading label="Reading the hosts…" />;
  const waiting = v.hosts.items.filter(waitsForApproval);
  const rest = v.hosts.items.filter(h => !waitsForApproval(h));
  const n = hostCounts(v.hosts.items);
  const test = FILTERS.find(f => f.value === only)?.test;
  const text = (h: Host) => `${h.metadata.name} ${modelWords(h)} ${h.status?.inventory?.serialNumber ?? ''} ${h.status?.claimedBy?.cluster ?? ''} ${(h.status?.inventory?.nics ?? []).map(x => `${x.mac} ${(x.addresses ?? []).join(' ')}`).join(' ')} ${Object.entries(ownLabels(h)).map(([k, x]) => `${k}=${x}`).join(' ')}`.toLowerCase();
  const rows = rest.filter(h => (!test || test(h)) && text(h).includes(q.trim().toLowerCase()));
  const add = (
    <>
      <LinkAction to={mediaHref()} icon="mdi:disc">
        Boot media
      </LinkAction>
      <LinkAction to={hrefFor('hosts', 'media', 'new')} variant="contained" icon="mdi:plus" reason={v.permissions.manageMedia === false ? 'Your role cannot make boot media (cloister-admin)' : null}>
        Add machines
      </LinkAction>
    </>
  );
  const cols: Column<Host>[] = [
    {
      id: 'name',
      header: 'Host',
      sort: h => h.metadata.name,
      cell: h => (
        <Box>
          <RLink to={hostHref(h.metadata.name)}>{h.metadata.name}</RLink>
          <Box sx={{ fontSize: t.type.small, color: t.muted }}>{modelWords(h)}</Box>
        </Box>
      ),
    },
    {
      id: 'state',
      header: 'State',
      sort: h => hostPhase(h).word,
      cell: h => (
        <Box>
          <StateLabel tone={hostPhase(h).tone} title={h.status?.message}>
            {hostPhase(h).word}
            {h.status?.phase === 'Installing' && h.status.progress !== undefined ? `, ${h.status.progress}%` : ''}
          </StateLabel>
          {h.spec?.maintenance && h.status?.phase !== 'Maintenance' && <Box sx={{ fontSize: t.type.small, color: t.muted }}>in maintenance</Box>}
          {['Releasing', 'Offline'].includes(h.status?.phase ?? '') && <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '45ch', whiteSpace: 'normal' }}>{byHand(h)}</Box>}
        </Box>
      ),
    },
    {
      id: 'cluster',
      header: 'Used by',
      sort: h => h.status?.claimedBy?.cluster ?? '',
      cell: h => {
        const c = h.status?.claimedBy;
        return c ? (
          <>
            <RLink to={clusterHref(c.cluster)}>{c.cluster}</RLink>, {c.pool}
          </>
        ) : h.spec?.reservedFor ? (
          <Box component="span" sx={{ color: t.muted }}>
            kept for {h.spec.reservedFor}
          </Box>
        ) : (
          '—'
        );
      },
    },
    { id: 'hardware', header: 'Hardware', minWidth: 760, cell: h => hardwareWords(h) },
    { id: 'address', header: 'Address', minWidth: 900, sort: h => hostAddress(h) ?? '', cell: h => (hostAddress(h) ? <Mono>{hostAddress(h)}</Mono> : '—') },
    { id: 'seen', header: 'Last seen', minWidth: 640, sort: h => h.status?.lastSeen ?? '', cell: h => <When at={h.status?.lastSeen} now={v.now} /> },
    { id: 'do', header: <Box sx={{ position: 'absolute', clip: 'rect(0 0 0 0)' }}>Actions</Box>, align: 'right', width: 56, cell: h => <HostMenu host={h} /> },
  ];
  return (
    <Page title="Physical machines" subtitle="Machines that can become nodes: they boot a Cloister media, tell what they are, and wait here." actions={add}>
      <ListProblem list={v.hosts} what="the hosts" />
      <MetalOff />
      {waiting.length > 0 && (
        <Band label="Machines that wait for approval">
          <Box component="h2" sx={{ m: 0, fontSize: t.type.title, fontWeight: 600 }}>
            {count(waiting.length, 'machine waits', 'machines wait')} for your approval
          </Box>
          <Box sx={{ color: t.bandMuted, mb: 1 }}>Nothing is written to a disk before you say so.</Box>
          <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0 }}>
            {waiting.map(h => (
              <Waiting key={h.metadata.name} host={h} />
            ))}
          </Box>
        </Band>
      )}
      {!v.hosts.error && (
        <Panel dense>
          {rest.length > 0 && (
            <Toolbar>
              <TextField size="small" label="Filter" value={q} onChange={e => setQ(e.target.value)} placeholder="Name, serial, MAC, label" inputProps={{ spellCheck: false }} InputLabelProps={{ shrink: true }} sx={{ minWidth: 220 }} />
              <Box sx={{ minWidth: 180 }}>
                <Pick label="State" value={only} onChange={setOnly} empty="Every state" options={FILTERS.map(f => ({ value: f.value, label: f.label }))} />
              </Box>
              <Box sx={{ flex: 1 }} />
              <Box sx={{ fontSize: t.type.small, color: t.muted, ...tabular }}>
                {n.free} free, {n.used} in use{n.trouble ? `, ${n.trouble} to look at` : ''}
              </Box>
            </Toolbar>
          )}
          <DataTable
            label="Hosts"
            rows={rows}
            columns={cols}
            rowKey={h => h.metadata.name}
            onOpen={h => nav.push(hostHref(h.metadata.name))}
            initialSort={{ id: 'name', dir: 'asc' }}
            empty={
              rest.length ? (
                <Empty icon="mdi:filter-off-outline" title="No host matches">
                  Change the words or the state.
                </Empty>
              ) : waiting.length ? (
                <Empty icon="mdi:server" title="No approved machines yet">
                  Approve one above, and pools of physical machines can use it.
                </Empty>
              ) : (
                <Empty icon="mdi:server-plus" title="No machines yet" action={<LinkAction to={hrefFor('hosts', 'media', 'new')} variant="contained">Make a boot media</LinkAction>}>
                  Make a boot media, start a machine from it (USB stick, virtual CD or network), and it shows up here within a minute or two.
                </Empty>
              )
            }
          />
        </Panel>
      )}
    </Page>
  );
}
