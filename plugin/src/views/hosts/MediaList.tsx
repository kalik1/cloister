/* The boot media: which are valid, for how long, how many machines came with each. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { lifeWords } from '../../model/bootmedia';
import { bytes } from '../../model/format';
import { mediaPhase } from '../../model/phase';
import { BootMedia } from '../../model/types';
import { ListProblem, Loading } from '../../shell/Gate';
import { hrefFor, mediaHref, useNav } from '../../shell/nav';
import { Column, DataTable } from '../../ui/DataTable';
import { Empty, LinkAction, Page, Panel, RLink } from '../../ui/kit';
import { Chip, StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { MetalOff } from './HostList';

export const MEDIA_REASON = 'Your role cannot make boot media (cloister-admin)';

export function MediaList() {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  if (!v.media.loaded) return <Loading label="Reading the boot media…" />;
  const add = (
    <LinkAction to={hrefFor('hosts', 'media', 'new')} variant="contained" icon="mdi:plus" reason={v.permissions.manageMedia === false ? MEDIA_REASON : null}>
      New boot media
    </LinkAction>
  );
  const cols: Column<BootMedia>[] = [
    {
      id: 'name',
      header: 'Media',
      sort: m => m.metadata.name,
      cell: m => (
        <Box>
          <RLink to={mediaHref(m.metadata.name)}>{m.metadata.name}</RLink>
          {m.spec?.description && <Box sx={{ fontSize: t.type.small, color: t.muted }}>{m.spec.description}</Box>}
        </Box>
      ),
    },
    {
      id: 'state',
      header: 'State',
      sort: m => mediaPhase(m).word,
      cell: m => (
        <StateLabel tone={mediaPhase(m).tone} title={m.status?.message}>
          {mediaPhase(m).word}
          {m.status?.downloadProgress !== undefined && m.status.phase === 'Preparing' ? `, ${m.status.downloadProgress}%` : ''}
        </StateLabel>
      ),
    },
    { id: 'life', header: 'Valid', sort: m => m.status?.expiresAt ?? '', cell: m => lifeWords(m, v.now) },
    { id: 'approve', header: 'Approval', cell: m => (m.spec?.autoApprove ? <Chip tone="warn">Automatic</Chip> : 'By a person') },
    { id: 'hosts', header: 'Machines', sort: m => m.status?.hosts ?? 0, cell: m => m.status?.hosts ?? 0 },
    { id: 'os', header: 'System', minWidth: 760, cell: m => [m.spec?.architecture ?? 'x86_64', m.status?.osVersion, m.status?.size ? bytes(m.status.size) : ''].filter(Boolean).join(', ') },
  ];
  return (
    <Page title="Boot media" subtitle="A small system on a USB stick, a virtual CD or the network. A machine that starts from it tells Cloister what it is." actions={add}>
      <ListProblem list={v.media} what="the boot media" />
      <MetalOff />
      {!v.media.error && (
        <Panel dense>
          <DataTable
            label="Boot media"
            rows={v.media.items}
            columns={cols}
            rowKey={m => m.metadata.name}
            onOpen={m => nav.push(mediaHref(m.metadata.name))}
            initialSort={{ id: 'life', dir: 'desc' }}
            empty={
              <Empty icon="mdi:disc" title="No boot media yet" action={add}>
                Make one, write it to a USB stick, and start your machines from it.
              </Empty>
            }
          />
        </Panel>
      )}
    </Page>
  );
}
