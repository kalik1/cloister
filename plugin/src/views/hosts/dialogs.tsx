/* Approve a host, knowing which disk is lost; release one, knowing what its pool does then. */

import Box from '@mui/material/Box';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import React from 'react';
import { useCloister } from '../../api/context';
import { approveAgain, diskId, diskWords, hardwareWords, hostProblems, installTarget, modelWords } from '../../model/hosts';
import { machineAskRefusal, problemOf } from '../../model/poolSpec';
import { Host } from '../../model/types';
import { previewChange } from '../../ui/ChangeDialog';
import { Field, RadioRows, TextInput } from '../../ui/form';
import { Mono, Notice } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import { Pick } from '../pools/controls';
import { FormDialog } from '../pools/dialogs';
import { Claim, release } from './actions';
import { Disks } from './Disks';

export function ApproveDialog({ host, onClose }: { host: Host; onClose: () => void }) {
  const t = useTokens();
  const [disk, setDisk] = React.useState<string | undefined>(host.spec?.installDisk);
  const [hostname, setHostname] = React.useState<string | undefined>(host.spec?.hostname);
  const [reserved, setReserved] = React.useState<string | undefined>(host.spec?.reservedFor);
  const [agreed, setAgreed] = React.useState(false);
  const v = useCloister();
  // Stays as it was when the dialog opened: the checks a person agreed to do not change under the pointer.
  const [again] = React.useState(() => approveAgain(host, v.now));
  const [vouched, setVouched] = React.useState(false);
  const target = installTarget(host, disk);
  const badName = problemOf(hostProblems({ hostname }), 'hostname');
  const approve = () => {
    const spec = { ...host.spec, approved: true, hostname, reservedFor: reserved };
    // The disk is written down even when it was only proposed: the one agreed to is the one that is erased.
    if (target.disk) spec.installDisk = diskId(target.disk);
    if (!hostname) delete spec.hostname;
    if (!reserved) delete spec.reservedFor;
    previewChange({
      title: `Approve ${host.metadata.name}${again ? ' again' : ''}`,
      op: 'update',
      before: host,
      after: { ...host, spec },
      danger: true,
      action: 'Approve and allow the erase',
      consequences: [
        <>
          When a pool takes the machine, everything on <Mono>{target.disk?.name}</Mono> ({target.disk ? diskWords(target.disk) : ''}) is erased for good.
        </>,
        'Nothing is written before a pool takes it.',
        reserved ? `Only pools of ${reserved} can take it.` : 'Any pool of physical machines can take it.',
      ],
    });
  };
  return (
    <FormDialog title={`Approve ${host.metadata.name}${again ? ' again' : ''}`} onClose={onClose} onNext={approve} reason={!host.status?.inventory ? 'The machine has not told its hardware yet.' : target.problem ?? badName ?? (again && !vouched ? 'Say that you started it from the media to go on.' : agreed ? null : 'Agree to the erase to go on.')}>
      {again && (
        <Notice tone="warn" title="It ran a node before: check it before you let it in again">
          {host.status?.message && <p>{host.status.message}</p>}
          <Box component="ul" sx={{ m: 0, pl: 2.5 }}>
            {again.checks.map(c => (
              <li key={c}>{c}</li>
            ))}
          </Box>
          <FormControlLabel sx={{ display: 'flex', mt: 0.5 }} control={<Checkbox checked={vouched} onChange={e => setVouched(e.target.checked)} />} label={<Box sx={{ fontWeight: 600, fontSize: t.type.body }}>I powered it off and started it from the media myself</Box>} />
        </Notice>
      )}
      <Box>
        {modelWords(host)}. {hardwareWords(host)}.
      </Box>
      <Box>
        <Box sx={{ fontWeight: 600, mb: 0.75 }}>The disk to install on</Box>
        <Disks
          host={host}
          wanted={disk}
          onChoose={x => {
            setDisk(x);
            setAgreed(false);
          }}
        />
      </Box>
      {target.disk && (
        <Notice tone="err" title={`Everything on ${target.disk.name} will be lost`}>
          {target.disk.hasData ? 'There is data on it now. ' : ''}Cloister writes its system over the whole disk. No other disk is touched.
          <FormControlLabel sx={{ display: 'flex', mt: 0.5 }} control={<Checkbox checked={agreed} onChange={e => setAgreed(e.target.checked)} />} label={<Box sx={{ fontWeight: 600, fontSize: t.type.body }}>Erase {target.disk.name} of {host.metadata.name}</Box>} />
        </Notice>
      )}
      <Box>
        <Field id="approve-hostname" label="Name of the node" field="spec.hostname" problem={badName}>
          <TextInput id="approve-hostname" value={hostname} onChange={setHostname} placeholder={host.metadata.name} mono width={280} />
        </Field>
        <Field id="approve-reserved" label="Keep it for" field="spec.reservedFor">
          <ClusterPick id="approve-reserved" label="Keep it for" value={reserved} onChange={setReserved} />
        </Field>
      </Box>
    </FormDialog>
  );
}

/** One hosted cluster, or any. */
export function ClusterPick({ id, label, value, onChange }: { id: string; label: string; value: string | undefined; onChange: (v: string | undefined) => void }) {
  const v = useCloister();
  return <Pick id={id} label={label} value={value} onChange={onChange} empty="Any cluster" width={280} options={v.clusters.items.map(c => ({ value: c.metadata.name, label: c.metadata.name }))} />;
}

export function ReleaseDialog({ host, claim, onClose }: { host: Host; claim: Claim | null; onClose: () => void }) {
  const smaller = claim && machineAskRefusal(claim.pool, 'remove');
  const another = claim && machineAskRefusal(claim.pool, 'replace');
  const [how, setHow] = React.useState<'smaller' | 'another'>('another');
  const c = host.status?.claimedBy;
  return (
    <FormDialog title={`Release ${host.metadata.name}`} onClose={onClose} onNext={() => claim && release(host, claim, how)} reason={claim ? (how === 'smaller' ? smaller : another) : c ? `Its pool ${c.pool} of ${c.cluster} cannot be read.` : 'No pool uses this host.'}>
      {c && (
        <Box>
          It is a node of the pool {c.pool} of {c.cluster}.
        </Box>
      )}
      <RadioRows<'smaller' | 'another'>
        name="release"
        label="What its pool does"
        value={how}
        onChange={setHow}
        choices={[
          { value: 'another', title: 'The pool takes another host', text: 'For a machine that needs work. It goes into maintenance; the pool takes a free host, or waits for one.', reason: another },
          { value: 'smaller', title: 'The pool gets smaller by one', text: 'For a machine you need elsewhere, or a pool that is too large.', reason: smaller },
        ]}
      />
    </FormDialog>
  );
}
