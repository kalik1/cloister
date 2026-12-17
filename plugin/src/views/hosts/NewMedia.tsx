/* A new boot media: how long it works, who approves the machines, what they are for. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { expiryIn, LIFETIMES, MAX_AUTO_HOURS, mediaName, mediaProblems, newMedia } from '../../model/bootmedia';
import { problemOf } from '../../model/poolSpec';
import { BootMediaSpec } from '../../model/types';
import { mediaHref, useNav } from '../../shell/nav';
import { previewChange } from '../../ui/ChangeDialog';
import { Field, KeyValueInput, ListInput, RadioRows, Step, TextInput } from '../../ui/form';
import { Action, LinkAction, Notice, Page, Panel } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import { More } from '../pools/controls';
import { SaveBar } from '../pools/PoolEditor';
import { Lines } from '../pools/PoolForm';
import { ClusterPick } from './dialogs';
import { MetalOff } from './HostList';
import { MEDIA_REASON } from './MediaList';
import { NetworkFields } from './NetworkFields';

export function NewMedia() {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const taken = v.media.items.map(m => m.metadata.name);
  const [name, setName] = React.useState(() => mediaName(v.now, taken));
  const [hours, setHours] = React.useState(String(LIFETIMES.find(l => l.hours === v.config?.spec?.metal?.mediaLifetimeHours)?.hours ?? 168));
  const [spec, setSpec] = React.useState<BootMediaSpec>({ architecture: 'x86_64', reservedFor: nav.query.get('cluster') || undefined, sshAuthorizedKeys: v.config?.spec?.defaults?.sshAuthorizedKeys });
  const set = (p: Partial<BootMediaSpec>) =>
    setSpec(s => {
      const next = { ...s, ...p } as Record<string, unknown>;
      for (const k of Object.keys(next)) if (next[k] === undefined) delete next[k];
      return next as BootMediaSpec;
    });
  const media = newMedia(name, { ...spec, expiresAt: expiryIn(Number(hours), v.now) });
  const problems = mediaProblems(media, taken, v.now);
  const bad = (f: string) => problemOf(problems, f);
  const within = (...f: string[]) => problems.filter(p => f.some(x => p.field.startsWith(x))).length;
  const create = () => {
    // The time runs from the click, not from when the form was opened.
    const fresh = newMedia(name, { ...spec, expiresAt: expiryIn(Number(hours), Date.now()) });
    previewChange({
      title: `Create the boot media ${name}`,
      op: 'create',
      after: fresh,
      action: 'Create boot media',
      warning: spec.autoApprove ? 'Every machine that starts from this media is installed without asking: its disk is erased as soon as a pool wants a host.' : undefined,
      consequences: ['The boot server downloads the base system once, about 1 GB, then makes the ISO.', `It works until ${new Date(fresh.spec!.expiresAt!).toLocaleString()}. You can revoke it before.`, 'It holds a key to enrol machines: keep it as you keep a password.'],
      until: { type: 'phase', kind: 'BootMedia', namespace: fresh.metadata.namespace, name, done: ['Ready'], failed: ['Failed'] },
      onDone: () => nav.push(mediaHref(name)),
    });
  };
  return (
    <Page title="New boot media" subtitle="One media serves as many machines as you like while it is valid." maxWidth={1000}>
      <MetalOff />
      <Panel>
        <Step n={1} title="What is it for?">
          <Field id="media-name" label="Name" field="metadata.name" problem={bad('metadata.name')}>
            <TextInput id="media-name" value={name} onChange={x => setName((x ?? '').trim())} mono />
          </Field>
          <Field id="media-description" label="Note" field="spec.description">
            <TextInput id="media-description" value={spec.description} onChange={x => set({ description: x })} placeholder="The three new servers of rack B" width={480} />
          </Field>
          <Field id="media-reserved" label="Keep its machines for" field="spec.reservedFor" help="Only this cluster can use the machines that start from it.">
            <ClusterPick id="media-reserved" label="Keep its machines for" value={spec.reservedFor} onChange={x => set({ reservedFor: x })} />
          </Field>
        </Step>
      </Panel>
      <Panel>
        <Step n={2} title="How long does it work?">
          <RadioRows name="media-life" label="How long it works" value={hours} onChange={setHours} choices={LIFETIMES.map(l => ({ value: String(l.hours), title: l.label, reason: spec.autoApprove && l.hours > MAX_AUTO_HOURS ? 'Too long with automatic approval.' : null }))} />
          <Box sx={{ fontSize: t.type.small, color: t.muted, mt: 1 }}>Who finds the stick after that can do nothing with it. Machines that are nodes keep running.</Box>
        </Step>
      </Panel>
      <Panel>
        <Step n={3} title="Who lets the machines in?">
          <RadioRows<'person' | 'auto'>
            name="media-approve"
            label="Who lets the machines in"
            value={spec.autoApprove ? 'auto' : 'person'}
            onChange={x => {
              set({ autoApprove: x === 'auto' ? true : undefined });
              if (x === 'auto' && Number(hours) > MAX_AUTO_HOURS) setHours(String(MAX_AUTO_HOURS));
            }}
            choices={[
              { value: 'person', title: 'A person looks at each', text: 'The machine shows up here with its disks. Nothing is erased before somebody approves it.' },
              {
                value: 'auto',
                title: 'Every machine, at once',
                text: 'For many equal machines in a closed room.',
                extra: (
                  <Notice tone="warn" title="Know what you open">
                    Any machine that starts from this media joins your clusters, also one you did not mean: one of its disks is erased (an empty one if it has one), and it gets the keys of a node. Machines that start from the network still wait for a person.
                  </Notice>
                ),
              },
            ]}
          />
        </Step>
      </Panel>
      <Panel>
        <More label="Labels, fixed address, processor, SSH keys, kernel arguments" problems={within('hostLabels', 'network', 'kernelArguments', 'sshAuthorizedKeys')}>
          <Field id="media-labels" label="Labels of its machines" field="spec.hostLabels" problem={bad('hostLabels')} help="Pools choose hosts by them.">
            <KeyValueInput id="media-labels" value={spec.hostLabels} onChange={x => set({ hostLabels: x })} keyLabel="Label (rack)" valueLabel="Value (b)" />
          </Field>
          <NetworkFields value={spec.network} onChange={x => set({ network: x })} problems={problems} help="For networks without DHCP. One machine at a time can use the media then." />
          <Field id="media-arch" label="Processor" field="spec.architecture">
            <RadioRows<'x86_64' | 'aarch64'>
              name="media-arch"
              label="Processor"
              value={spec.architecture ?? 'x86_64'}
              onChange={x => set({ architecture: x })}
              choices={[
                { value: 'x86_64', title: 'Intel or AMD (x86_64)' },
                { value: 'aarch64', title: 'Arm (aarch64)' },
              ]}
            />
          </Field>
          <Field id="media-ssh" label="SSH keys" field="spec.sshAuthorizedKeys" problem={bad('sshAuthorizedKeys')} help="To look into a machine that started from the media and does not show up here (user core).">
            <Lines id="media-ssh" label="SSH keys" value={spec.sshAuthorizedKeys} onChange={x => set({ sshAuthorizedKeys: x })} placeholder="ssh-ed25519 AAAA... name" />
          </Field>
          <Field id="media-kargs" label="Kernel arguments" field="spec.kernelArguments" problem={bad('kernelArguments')} help="For machines with a serial console, or hardware that needs one.">
            <ListInput id="media-kargs" value={spec.kernelArguments} onChange={x => set({ kernelArguments: x })} placeholder="console=ttyS0, then Enter" options={['console=ttyS0', 'console=ttyS1,115200', 'nomodeset']} />
          </Field>
        </More>
      </Panel>
      <SaveBar problems={problems} reason={v.permissions.manageMedia === false ? MEDIA_REASON : null}>
        {off => (
          <>
            <Action variant="contained" reason={off} onClick={create}>
              Review and create
            </Action>
            <LinkAction to={mediaHref()} variant="text">
              Cancel
            </LinkAction>
          </>
        )}
      </SaveBar>
    </Page>
  );
}
