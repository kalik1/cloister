/* One boot media: download the ISO, write the stick, start from the network, the machines it brought, revoke. */

import Box from '@mui/material/Box';
import ToggleButton from '@mui/material/ToggleButton';
import ToggleButtonGroup from '@mui/material/ToggleButtonGroup';
import React from 'react';
import { errorText } from '../../api/client';
import { useCloister } from '../../api/context';
import { downloadMedia, gatewayErrorWords, NetworkStart } from '../../api/gateway';
import { Instruction, lifeWords, networkProgress, revokeLines, unusable, usbSteps, WriterOS } from '../../model/bootmedia';
import { bytes } from '../../model/format';
import { hostPhase, mediaPhase } from '../../model/phase';
import { BootMedia } from '../../model/types';
import { ListProblem, Loading, useGatewayReason } from '../../shell/Gate';
import { clusterHref, hostHref, mediaHref, useNav } from '../../shell/nav';
import { previewChange } from '../../ui/ChangeDialog';
import { CodeBlock, CopyButton } from '../../ui/Copy';
import { Column, DataTable } from '../../ui/DataTable';
import { Action, Band, Columns, Empty, KV, LinkAction, Mono, Notice, Page, Panel, Progress, RLink, When } from '../../ui/kit';
import { Glyph, StateLabel } from '../../ui/Mark';
import { bandPrimaryButton } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';
import { MEDIA_REASON } from './MediaList';

const isoFile = (m: BootMedia) => `cloister-${m.metadata.name}.iso`;

function Steps({ list }: { list: Instruction[] }) {
  return (
    <Box component="ol" sx={{ m: 0, pl: 2.5, '& li': { mb: 1.5 } }}>
      {list.map((s, i) => (
        <li key={i}>
          <Box sx={{ mb: s.code ? 0.75 : 0 }}>{s.text}</Box>
          {s.code && <CodeBlock label={`Command of step ${i + 1}`} text={s.code} maxHeight={280} />}
        </li>
      ))}
    </Box>
  );
}

/** The table keeps a cell on one line and cuts it off. These are for reading and copying, so they go on. */
const whole = { whiteSpace: 'normal', overflowWrap: 'anywhere' } as const;

const ruleColumns: Column<NetworkStart['rules'][number]>[] = [
  { id: 'client', header: 'Who asks', cell: r => r.client },
  { id: 'match', header: 'How the DHCP server knows it', cell: r => r.match },
  {
    id: 'file',
    header: 'Boot file (option 67)',
    cell: r => (
      <Box sx={{ display: 'flex', alignItems: 'center', gap: 0.5, ...whole }}>
        <Mono>{r.bootFile}</Mono>
        <CopyButton text={r.bootFile} what={`the boot file for ${r.client}`} />
      </Box>
    ),
  },
  { id: 'also', header: 'Also', cell: r => <Box sx={whole}>{r.also}</Box> },
];

/** What a person sets by hand in the DHCP server of the network. All values come from the gateway. */
function NetworkValues({ url, network }: { url: string; network?: NetworkStart }) {
  const chain = { text: 'A machine that has iPXE itself needs only this line at its prompt, after "dhcp":', code: `chain ${network ? `${network.folder}cloister.ipxe` : url}` };
  if (!network)
    return (
      <>
        <Steps list={[chain]} />
        <Notice>The gateway of this Cloister is older than the console and does not know the values for a DHCP server. Update Cloister to see them.</Notice>
      </>
    );
  return (
    <>
      <Box sx={{ mb: 1.5 }}>Set these values in the DHCP server of your network. Cloister runs none, and changes nothing on your network.</Box>
      <DataTable label="Values for the DHCP server" rows={network.rules} columns={ruleColumns} rowKey={r => r.client} empty={null} />
      <Box sx={{ mt: 2 }}>
        <Steps
          list={[
            { text: 'For BIOS and UEFI, bring the files to the top folder of your TFTP server. This also checks them:', code: network.fetchFiles },
            { text: 'With dnsmasq as the only DHCP server of the network, this is the whole configuration. Change the first two lines to your addresses:', code: network.dnsmasqTFTP },
            { text: 'Or, for machines with UEFI HTTP Boot, without a TFTP server:', code: network.dnsmasqHTTP },
            chain,
          ]}
        />
      </Box>
    </>
  );
}

/** The system people read this on: the one they will most likely write the stick with. */
export const guessOS = (ua = navigator.userAgent): WriterOS => (/Windows/i.test(ua) ? 'windows' : /Mac/i.test(ua) ? 'macos' : 'linux');

function revoke(m: BootMedia) {
  return previewChange({
    title: `Revoke ${m.metadata.name}`,
    op: 'update',
    before: m,
    after: { ...m, spec: { ...m.spec, revoked: true } },
    danger: true,
    action: 'Revoke',
    consequences: revokeLines(m),
    until: { type: 'phase', kind: 'BootMedia', namespace: m.metadata.namespace, name: m.metadata.name, done: ['Revoked'], failed: [] },
  });
}

function remove(m: BootMedia, onDone: () => void) {
  return previewChange({
    title: `Delete the boot media ${m.metadata.name}`,
    op: 'delete',
    before: m,
    danger: true,
    action: 'Delete boot media',
    typeToConfirm: m.metadata.name,
    consequences: revokeLines(m),
    onDone,
  });
}

export function MediaPage({ name }: { name: string }) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const gateway = useGatewayReason();
  const [busy, setBusy] = React.useState<'iso' | 'pxe' | null>(null);
  const [error, setError] = React.useState<string | null>(null);
  const [pxe, setPxe] = React.useState<{ url: string | null; until?: string; network?: NetworkStart } | null>(null);
  const [os, setOs] = React.useState<WriterOS>(() => guessOS());
  const m = v.media.items.find(x => x.metadata.name === name);
  if (!m)
    return v.media.loaded ? (
      <Page title={name}>
        <ListProblem list={v.media} what="the boot media" />
        {!v.media.error && (
          <Empty icon="mdi:disc-alert" title={`There is no boot media named ${name}`} action={<LinkAction to={mediaHref()}>All boot media</LinkAction>} />
        )}
      </Page>
    ) : (
      <Loading label="Reading the boot media…" />
    );
  const no = unusable(m, v.now);
  const off = v.permissions.downloadMedia === false ? 'Your role cannot download boot media (cloister-admin)' : gateway ?? no;
  const rights = v.permissions.manageMedia === false ? MEDIA_REASON : null;
  const hosts = v.hosts.items.filter(h => h.status?.bootMedia === name);
  const ph = mediaPhase(m);
  const came = networkProgress(m, v.now);
  /** The links are signed and short-lived: asked for at the click, never kept beyond this page. */
  const ask = async (what: 'iso' | 'pxe') => {
    setBusy(what);
    setError(null);
    try {
      const a = await downloadMedia(name);
      if (what === 'iso') window.location.assign(a.isoURL);
      else setPxe({ url: a.ipxeURL ?? null, until: a.ipxeExpiresAt, network: a.network });
    } catch (e) {
      setError((e as { status?: number }).status === 409 ? errorText(e) : gatewayErrorWords(e as { status?: number; message?: string }, 'the boot media'));
    } finally {
      setBusy(null);
    }
  };
  return (
    <Page
      title={name}
      subtitle={m.spec?.description ?? 'Boot media'}
      actions={
        <>
          <Action color="error" reason={rights ?? (m.spec?.revoked ? 'It is revoked already' : null)} onClick={() => revoke(m)}>
            Revoke
          </Action>
          <Action icon="mdi:trash-can-outline" color="error" reason={rights} onClick={() => remove(m, () => nav.push(mediaHref()))}>
            Delete
          </Action>
        </>
      }
    >
      <Band label="The media now">
        <Box sx={{ display: 'flex', gap: 2, flexWrap: 'wrap', alignItems: 'center' }}>
          <Box sx={{ flex: '1 1 320px', minWidth: 0 }}>
            <Box sx={{ fontSize: t.type.title, fontWeight: 600, display: 'flex', alignItems: 'center', gap: 1 }}>
              <Glyph tone={ph.tone} size={11} />
              {ph.word}
            </Box>
            <Box sx={{ color: t.bandMuted }}>{no ?? `${lifeWords(m, v.now)}, until ${new Date(m.status?.expiresAt ?? m.spec?.expiresAt ?? v.now).toLocaleString()}.`}</Box>
          </Box>
          <Action icon="mdi:download-outline" variant="contained" sx={bandPrimaryButton(t)} reason={off} disabled={busy !== null} onClick={() => ask('iso')}>
            {busy === 'iso' ? 'Asking for the link…' : `Download the ISO${m.status?.size ? ` (${bytes(m.status.size)})` : ''}`}
          </Action>
        </Box>
        {ph.word === 'Preparing' && (
          <Box sx={{ mt: 1.5 }}>
            <Progress pct={m.status?.downloadProgress} label="Getting the base system" />
          </Box>
        )}
      </Band>
      {error && (
        <Notice tone="err" title="There is no link to download">
          {error}
        </Notice>
      )}
      {m.spec?.autoApprove && !no && (
        <Notice tone="warn" title="It lets every machine in">
          What starts from it is installed without asking, and its disk is erased. Revoke it when your machines are here.
        </Notice>
      )}
      {!no && (
        // The table of the network start needs the width of the page.
        <Columns min={pxe?.network ? 900 : 440}>
          <Panel
            title="From a USB stick"
            actions={
              <ToggleButtonGroup exclusive size="small" value={os} onChange={(_e, x) => x && setOs(x)} aria-label="Your system">
                {(
                  [
                    ['linux', 'Linux'],
                    ['macos', 'macOS'],
                    ['windows', 'Windows'],
                  ] as const
                ).map(([id, label]) => (
                  <ToggleButton key={id} value={id} sx={{ textTransform: 'none', py: 0.25 }}>
                    {label}
                  </ToggleButton>
                ))}
              </ToggleButtonGroup>
            }
          >
            <Steps list={[{ text: 'Download the ISO with the button above. It is the same for every machine.' }, ...usbSteps(os, isoFile(m))]} />
            <Box sx={{ color: t.muted, fontSize: t.type.small }}>Servers with remote control (iDRAC, iLO) can start from the ISO as a virtual CD, without a stick. Then start the machine from it: it shows up under Hosts in a minute or two.</Box>
          </Panel>
          <Panel title="From the network (PXE)">
            {pxe ? (
              pxe.url ? (
                <>
                  <NetworkValues url={pxe.url} network={pxe.network} />
                  <Box sx={{ color: t.muted, fontSize: t.type.small }}>
                    The addresses hold a signature{pxe.until ? `, valid until ${new Date(pxe.until).toLocaleString()}` : ''}: who has them can start machines with this media. Machines that start this way always wait for a person.
                  </Box>
                </>
              ) : (
                <Notice>The boot server has no plain HTTP port, which iPXE needs. Use the ISO, or ask the administrator who installed Cloister.</Notice>
              )
            ) : (
              <>
                <Box sx={{ mb: 1.5 }}>For many machines, and for those without a USB port. Your own DHCP server sends them here; Cloister changes nothing on your network.</Box>
                <Action icon="mdi:lan-connect" reason={off} disabled={busy !== null} onClick={() => ask('pxe')}>
                  {busy === 'pxe' ? 'Asking for the link…' : 'Show the PXE address and settings'}
                </Action>
              </>
            )}
            <Box role="status" sx={{ mt: 1.5 }}>
              <Box sx={{ fontWeight: 600 }}>{came.title}</Box>
              <Box sx={{ color: t.muted, fontSize: t.type.small }}>{came.text}</Box>
            </Box>
          </Panel>
        </Columns>
      )}
      <Columns min={380}>
        <Panel title="Its settings">
          <KV
            rows={[
              ['Processor', m.spec?.architecture === 'aarch64' ? 'Arm (aarch64)' : 'Intel or AMD (x86_64)'],
              ['Base system', m.status?.osVersion ? `Fedora CoreOS ${m.status.osVersion}` : 'Not known yet'],
              ['Approval', m.spec?.autoApprove ? 'Automatic' : 'By a person'],
              ['Keep its machines for', m.spec?.reservedFor ? <RLink to={clusterHref(m.spec.reservedFor)}>{m.spec.reservedFor}</RLink> : 'Any cluster'],
              ['Labels', Object.entries(m.spec?.hostLabels ?? {}).map(([k, x]) => `${k}=${x}`).join(', ') || 'None'],
              ['Address', m.spec?.network?.address ?? 'From DHCP'],
              m.spec?.kernelArguments?.length ? ['Kernel arguments', m.spec.kernelArguments.join(' ')] : null,
              ['Created', <When key="c" at={m.metadata.creationTimestamp} now={v.now} />],
            ]}
          />
        </Panel>
        <Panel title="Machines that started from it">
          {hosts.length ? (
            <KV
              rows={hosts.map(h => [
                <RLink key="l" to={hostHref(h.metadata.name)}>
                  {h.metadata.name}
                </RLink>,
                <StateLabel key="s" tone={hostPhase(h).tone}>
                  {hostPhase(h).word}
                </StateLabel>,
              ])}
            />
          ) : (
            <Box sx={{ color: t.muted }}>None yet.{no ? '' : ' A machine that started from it and does not show up here cannot reach this cluster: check its network.'}</Box>
          )}
        </Panel>
      </Columns>
    </Page>
  );
}
