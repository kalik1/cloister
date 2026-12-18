/* One machine: where it is on its way, its disks, its hardware, its network, who uses it, its settings. */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import CircularProgress from '@mui/material/CircularProgress';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import yaml from 'js-yaml';
import React from 'react';
import { useCloister } from '../../api/context';
import { bytes } from '../../model/format';
import { byHand, hardwareWords, hostReasons, hostTimeline, installTarget, modelWords, ownLabels, TimelineStep, waitsForApproval } from '../../model/hosts';
import { conditionTone, hostConditionTone, hostPhase, releasedFrom } from '../../model/phase';
import { quantity } from '../../model/schemaForm';
import { condition, Host, SYSTEM_NAMESPACE } from '../../model/types';
import { ListProblem, Loading } from '../../shell/Gate';
import { clusterHref, hostHref, hrefFor, mediaHref, poolHref, useNav } from '../../shell/nav';
import { CodeBlock } from '../../ui/Copy';
import { Action, Band, Columns, Empty, KV, LinkAction, Mono, Notice, Page, Panel, Progress, RLink, Stack, When } from '../../ui/kit';
import { Chip, Glyph, StateLabel } from '../../ui/Mark';
import { bandPrimaryButton, STATE } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';
import { Events } from '../pools/Events';
import { useEvents } from '../pools/useEvents';
import { approveHost, HOST_REASON } from './actions';
import { Disks } from './Disks';
import { EditHost } from './EditHost';
import { HostMenu } from './HostMenu';

const TABS = [
  { id: 'machine', label: 'Machine' },
  { id: 'edit', label: 'Edit' },
  { id: 'yaml', label: 'YAML' },
];

const WORDS = { done: 'Done', now: 'Now', next: 'Later', problem: 'Failed' } as const;

function Timeline({ steps, now }: { steps: TimelineStep[]; now: number }) {
  const t = useTokens();
  return (
    <Box component="ol" aria-label="The way to a node" sx={{ listStyle: 'none', m: 0, p: 0, display: 'grid', gridTemplateColumns: { xs: '1fr', md: `repeat(${steps.length}, minmax(0, 1fr))` }, gap: { xs: 1.25, md: 1.5 } }}>
      {steps.map(s => (
        <Box component="li" key={s.id} aria-current={s.state === 'now' ? 'step' : undefined} sx={{ borderTop: { md: `2px solid ${s.state === 'done' ? t.bandText : s.state === 'problem' ? STATE.err : s.state === 'now' ? STATE.move : t.bandEdge}` }, pt: { md: 1 }, display: { xs: 'grid', md: 'block' }, gridTemplateColumns: '24px 1fr', opacity: s.state === 'next' ? 0.65 : 1 }}>
          <Box sx={{ height: 20, color: t.bandText }}>
            {s.state === 'now' ? <CircularProgress size={14} thickness={6} sx={{ color: STATE.move }} aria-hidden /> : <Icon icon={s.state === 'done' ? 'mdi:check' : s.state === 'problem' ? 'mdi:alert-circle' : 'mdi:circle-outline'} width={16} aria-hidden />}
          </Box>
          <Box>
            <Box sx={{ fontWeight: 600, fontSize: t.type.body }}>{s.title}</Box>
            <Box sx={{ fontSize: t.type.small, color: t.bandMuted }}>
              {s.text}
              {s.at ? (
                <>
                  , <When at={s.at} now={now} />
                </>
              ) : null}
            </Box>
            <Box component="span" sx={{ position: 'absolute', clip: 'rect(0 0 0 0)', width: '1px', height: '1px', overflow: 'hidden' }}>
              {WORDS[s.state]}
            </Box>
          </Box>
        </Box>
      ))}
    </Box>
  );
}

export function HostPage({ name, tab }: { name: string; tab?: string }) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const h = v.hosts.items.find(x => x.metadata.name === name);
  if (!h)
    return v.hosts.loaded ? (
      <Page title={name}>
        <ListProblem list={v.hosts} what="the hosts" />
        {!v.hosts.error && (
          <Empty icon="mdi:server-off" title={`There is no host named ${name}`} action={<LinkAction to={hrefFor('hosts')}>All hosts</LinkAction>}>
            It may have been deleted. If it boots a valid media again, it comes back.
          </Empty>
        )}
      </Page>
    ) : (
      <Loading label="Reading the host…" />
    );
  const ph = hostPhase(h);
  const now = TABS.some(x => x.id === tab) ? tab! : 'machine';
  const waits = waitsForApproval(h);
  const todo = byHand(h);
  return (
    <Page title={name} subtitle={`${modelWords(h)}. ${hardwareWords(h)}.`} actions={<HostMenu host={h} button />}>
      <Band label="The machine now">
        <Box sx={{ display: 'flex', gap: 2, flexWrap: 'wrap', alignItems: 'flex-start', mb: 2.5 }}>
          <Box sx={{ flex: '1 1 320px', minWidth: 0 }}>
            <Box sx={{ fontSize: t.type.title, fontWeight: 600, display: 'flex', alignItems: 'center', gap: 1 }}>
              <Glyph tone={ph.tone} size={11} />
              {ph.word}
            </Box>
            {h.status?.message && <Box>{h.status.message}</Box>}
            {todo && <Box sx={{ color: t.bandMuted, maxWidth: '70ch' }}>{todo}</Box>}
            <Box sx={{ fontSize: t.type.small, color: t.bandMuted }}>
              Last seen <When at={h.status?.lastSeen} now={v.now} />
              {h.status?.poweredOn !== undefined ? `, power ${h.status.poweredOn ? 'on' : 'off'}` : ''}
            </Box>
          </Box>
          {waits && (
            <Action variant="contained" sx={bandPrimaryButton(t)} onClick={() => approveHost(h)} reason={v.permissions.manageHosts === false ? HOST_REASON : h.status?.inventory ? null : 'It has not told its hardware yet'}>
              {releasedFrom(h) === null ? 'Look and approve' : 'Approve again'}
            </Action>
          )}
        </Box>
        {h.status?.phase === 'Installing' && (
          <Box sx={{ mb: 2 }}>
            <Progress pct={h.status.progress} label="Writing the system" />
          </Box>
        )}
        <Timeline steps={hostTimeline(h)} now={v.now} />
      </Band>
      {h.spec?.maintenance && <Notice title="In maintenance">No pool takes it until you end the maintenance.</Notice>}
      <Tabs value={now} onChange={(_e, x) => nav.push(hostHref(name, x))} aria-label="Parts of the host" sx={{ borderBottom: `1px solid ${t.rule}`, minHeight: 40 }}>
        {TABS.map(x => (
          <Tab key={x.id} value={x.id} label={x.label} id={`host-tab-${x.id}`} aria-controls="host-panel" sx={{ textTransform: 'none', minHeight: 40, fontWeight: 600 }} />
        ))}
      </Tabs>
      <Box role="tabpanel" id="host-panel" aria-labelledby={`host-tab-${now}`} sx={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
        {now === 'machine' && <Machine h={h} />}
        {now === 'edit' && <EditHost key={h.metadata.uid} host={h} />}
        {now === 'yaml' && (
          <Panel title="The object in Kubernetes">
            <CodeBlock label="Host as YAML" text={yaml.dump({ ...h, metadata: { ...h.metadata, managedFields: undefined } }, { skipInvalid: true, noRefs: true, lineWidth: 120 })} maxHeight={720} />
          </Panel>
        )}
      </Box>
    </Page>
  );
}

function Machine({ h }: { h: Host }) {
  const t = useTokens();
  const v = useCloister();
  const i = h.status?.inventory;
  const target = installTarget(h);
  const claim = h.status?.claimedBy;
  const labels = Object.entries(ownLabels(h));
  const bmc = condition(h, 'BMCReady');
  const events = useEvents(SYSTEM_NAMESPACE, (kind, n) => kind === 'Host' && n === h.metadata.name);
  return (
    <>
      <Columns min={420}>
        <Stack>
          <Panel title="Disks">
            {target.problem && (
              <Notice tone="warn" sx={{ mb: 1.5 }}>
                {target.problem}
              </Notice>
            )}
            <Disks host={h} />
            {!target.chosen && target.disk && h.status?.phase !== 'Joined' && <Box sx={{ fontSize: t.type.small, color: t.muted, mt: 1 }}>Nobody chose a disk: Cloister takes the smallest empty one of 20 GB or more, and one with data only when there is no other. Choose another under Edit.</Box>}
          </Panel>
          <Panel title="Hardware">
            {i ? (
              <KV
                rows={[
                  ['Model', modelWords(h)],
                  i.serialNumber ? ['Serial number', <Mono key="s">{i.serialNumber}</Mono>] : null,
                  ['CPU', [i.cpus ? `${i.cpus} threads` : '', i.cpuModel].filter(Boolean).join(', ') || '—'],
                  ['Memory', bytes(quantity(i.memory))],
                  ['Architecture', i.architecture ?? '—'],
                  ['Firmware', i.firmware ?? '—'],
                  i.gpus?.length ? ['GPUs', i.gpus.join(', ')] : null,
                  i.systemUUID ? ['UUID', <Mono key="u">{i.systemUUID}</Mono>] : null,
                ]}
              />
            ) : (
              <Box sx={{ color: t.muted }}>It has not told its hardware yet. That takes a minute after it booted the media.</Box>
            )}
          </Panel>
          <Panel title="Remote control (BMC)">
            {h.spec?.bmc ? (
              <KV
                rows={[
                  ['Address', <Mono key="a">{h.spec.bmc.address}</Mono>],
                  ['Power', h.status?.poweredOn === undefined ? 'Not known' : h.status.poweredOn ? 'On' : 'Off'],
                  ['Connection', <StateLabel key="c" tone={conditionTone(bmc)} wrap>{bmc ? (bmc.status === 'True' ? 'It answers' : bmc.message || 'It does not answer') : 'Not tried yet'}</StateLabel>],
                  h.spec.bmc.insecureSkipVerify ? ['Certificate', 'Not checked'] : null,
                ]}
              />
            ) : (
              <Box>
                {hostReasons(h).power} With it Cloister can turn the machine on and off, and boot the media when it is released, with nobody at the machine.
                <Box sx={{ mt: 1 }}>
                  <LinkAction to={hostHref(h.metadata.name, 'edit')}>Add it</LinkAction>
                </Box>
              </Box>
            )}
          </Panel>
        </Stack>
        <Stack>
          <Panel title="Who uses it">
            <KV
              rows={[
                ['Cluster', claim ? <RLink to={clusterHref(claim.cluster)}>{claim.cluster}</RLink> : 'None'],
                claim ? ['Pool', <RLink key="p" to={poolHref(claim.cluster, claim.pool)}>{claim.pool}</RLink>] : null,
                ['Kept for', h.spec?.reservedFor ?? 'Any cluster'],
                ['Name of the node', <Mono key="n">{h.spec?.hostname || h.metadata.name}</Mono>],
                ['Labels', labels.length ? <Box key="l" sx={{ display: 'flex', gap: 0.5, flexWrap: 'wrap' }}>{labels.map(([k, x]) => <Chip key={k} tone="idle">{`${k}=${x}`}</Chip>)}</Box> : 'None: pools choose hosts by label'],
                ['When released', h.spec?.wipeOnRelease === false ? 'Its disk is left as it is' : 'Its disk is erased'],
                h.status?.bootMedia ? ['Booted with', <RLink key="m" to={mediaHref(h.status.bootMedia)}>{h.status.bootMedia}</RLink>] : null,
              ]}
            />
          </Panel>
          <Panel title="Network">
            {(i?.nics ?? []).map(n => (
              <Box key={n.name} sx={{ mb: 1 }}>
                <Box sx={{ display: 'flex', gap: 1, flexWrap: 'wrap', alignItems: 'baseline' }}>
                  <Mono>{n.name}</Mono>
                  <StateLabel tone={n.linkUp ? 'ok' : 'idle'}>{n.linkUp ? `Connected${n.speedMbps ? `, ${n.speedMbps >= 1000 ? `${n.speedMbps / 1000} Gbit/s` : `${n.speedMbps} Mbit/s`}` : ''}` : 'No cable'}</StateLabel>
                </Box>
                <Box sx={{ fontSize: t.type.small, color: t.muted }}>
                  <Mono>{[n.mac, ...(n.addresses ?? [])].join(', ')}</Mono>
                </Box>
              </Box>
            ))}
            {!i?.nics?.length && <Box sx={{ color: t.muted }}>No network card reported.</Box>}
            <Box sx={{ mt: 1 }}>{h.spec?.network ? <>As a node it has the fixed address <Mono>{h.spec.network.address}</Mono>.</> : 'As a node it asks DHCP for its address.'}</Box>
          </Panel>
          {!!h.status?.conditions?.length && (
            <Panel title="Conditions">
              <KV
                rows={h.status.conditions.map(c => [
                  c.type,
                  <StateLabel key={c.type} tone={hostConditionTone(h, c)} wrap>
                    {c.status === 'True' ? 'Yes' : c.status !== 'False' ? 'Not known' : hostConditionTone(h, c) === 'move' ? 'Not yet' : 'No'}
                    {c.message ? `. ${c.message}` : ''}
                  </StateLabel>,
                ])}
              />
            </Panel>
          )}
        </Stack>
      </Columns>
      <Panel title="What happened">
        <Events lines={events.lines} error={events.error} now={v.now} />
      </Panel>
    </>
  );
}
