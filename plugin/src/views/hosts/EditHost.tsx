/*
 * The settings of a host. The user name and password of its management
 * controller go into a Secret: they are written, never read back, so the
 * fields are always empty when the form opens.
 */

import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import React from 'react';
import { useCloister } from '../../api/context';
import { hostProblems, installTarget, ownLabels } from '../../model/hosts';
import { FieldProblem, nodeLabelProblem, problemOf } from '../../model/poolSpec';
import { BMCSpec, Host, HostSpec } from '../../model/types';
import { hostHref, useNav } from '../../shell/nav';
import { ChangeStep, previewChange } from '../../ui/ChangeDialog';
import { Field, FormSection, KeyValueInput, TextInput } from '../../ui/form';
import { Action, LinkAction, Notice, Panel } from '../../ui/kit';
import { Check } from '../pools/controls';
import { SaveBar } from '../pools/PoolEditor';
import { HOST_REASON } from './actions';
import { ClusterPick } from './dialogs';
import { Disks } from './Disks';
import { NetworkFields } from './NetworkFields';

export function EditHost({ host }: { host: Host }) {
  const v = useCloister();
  const nav = useNav();
  const [base] = React.useState(host);
  const [spec, setSpec] = React.useState<HostSpec>(host.spec ?? {});
  const [labels, setLabels] = React.useState<Record<string, string> | undefined>(ownLabels(host));
  const [user, setUser] = React.useState('');
  const [password, setPassword] = React.useState('');
  const set = (p: Partial<HostSpec>) =>
    setSpec(s => {
      const next = { ...s, ...p } as Record<string, unknown>;
      for (const k of Object.keys(next)) if (next[k] === undefined) delete next[k];
      return next as HostSpec;
    });
  const setBmc = (p: Partial<BMCSpec>) => set({ bmc: { address: '', credentialsSecretName: secretName, ...spec.bmc, ...p } });
  const secretName = spec.bmc?.credentialsSecretName || `${host.metadata.name}-bmc`;
  const problems: FieldProblem[] = [
    ...hostProblems(spec),
    ...Object.entries(labels ?? {}).flatMap(([k, x]) => (nodeLabelProblem(k, x) ? [{ field: 'labels', text: nodeLabelProblem(k, x)! }] : [])),
    ...(!user !== !password ? [{ field: 'bmc.credentials', text: 'Give both the user name and the password, or neither to keep those stored.' }] : []),
    ...(spec.bmc && !base.spec?.bmc && !user ? [{ field: 'bmc.credentials', text: 'Cloister needs a user name and a password to talk to it.' }] : []),
  ];
  const bad = (f: string) => problemOf(problems, f);
  const keep = Object.fromEntries(Object.entries(base.metadata.labels ?? {}).filter(([k]) => !(k in ownLabels(base))));
  const after: Host = { ...base, metadata: { ...base.metadata, labels: { ...keep, ...labels } }, spec };
  const same = !user && JSON.stringify([base.spec ?? {}, ownLabels(base)]) === JSON.stringify([spec, labels ?? {}]);
  const diskMoved = spec.installDisk !== base.spec?.installDisk && !!spec.approved;
  const target = installTarget(host, spec.installDisk);
  const back = hostHref(host.metadata.name);
  const save = () => {
    const others: ChangeStep[] = user
      ? [{ op: 'create', when: 'before', after: { apiVersion: 'v1', kind: 'Secret', metadata: { name: secretName, namespace: host.metadata.namespace }, type: 'Opaque', stringData: { username: user, password } } as ChangeStep['after'] }]
      : [];
    previewChange({
      title: `Change ${host.metadata.name}`,
      op: 'update',
      before: base,
      after,
      others,
      action: 'Apply',
      danger: diskMoved,
      consequences: [
        ...(diskMoved && target.disk ? [`From now on ${target.disk.name} is the disk that is erased when a pool takes the machine.`] : []),
        ...(host.status?.claimedBy ? ['It is a node now: name, disk and address count from its next installation.'] : []),
        ...(user ? ['The user name and password are stored in a Secret. The console cannot read them back.'] : []),
      ],
      onDone: () => nav.push(back),
    });
  };
  return (
    <>
      <Panel>
        <FormSection title="As a node">
          <Field id="host-hostname" label="Name of the node" field="spec.hostname" problem={bad('hostname')} help="Empty: the name of the host.">
            <TextInput id="host-hostname" value={spec.hostname} onChange={x => set({ hostname: x })} placeholder={host.metadata.name} mono />
          </Field>
          <Field id="host-labels" label="Labels" field="metadata.labels" problem={bad('labels')} help="Pools choose hosts by label, such as rack=a or gpu=yes.">
            <KeyValueInput id="host-labels" value={labels} onChange={setLabels} keyLabel="Label (rack)" valueLabel="Value (a)" />
          </Field>
          <Field id="host-reserved" label="Keep it for" field="spec.reservedFor">
            <ClusterPick id="host-reserved" label="Keep it for" value={spec.reservedFor} onChange={x => set({ reservedFor: x })} />
          </Field>
          <NetworkFields value={spec.network} onChange={x => set({ network: x })} problems={problems} help="For networks without DHCP. It counts from the next installation." />
        </FormSection>
        <FormSection title="The disk to erase and install on">
          <Disks host={host} wanted={spec.installDisk} onChoose={x => set({ installDisk: x })} />
          <Check label="Erase it again when the host leaves its pool" help="Off: the disk keeps what the node wrote. Turn it off only if you clean the disks yourself." checked={spec.wipeOnRelease !== false} onChange={x => set({ wipeOnRelease: x })} />
        </FormSection>
        <FormSection title="Remote control (BMC)" intro="The small computer beside the machine that turns it on and off: iDRAC, iLO, XCC or any other that speaks Redfish.">
          <Check label="Cloister may control its power" checked={!!spec.bmc} onChange={x => (x ? setBmc({}) : set({ bmc: undefined }))} />
          {spec.bmc && (
            <>
              <Field id="bmc-address" label="Address" field="spec.bmc.address" problem={bad('bmc.address')}>
                <TextInput id="bmc-address" value={spec.bmc.address} onChange={x => setBmc({ address: x ?? '' })} placeholder="https://192.0.2.5/redfish/v1/Systems/1" mono width={480} />
              </Field>
              <Field id="bmc-user" label="User name" problem={bad('bmc.credentials')} help={base.spec?.bmc ? 'Empty: the stored one stays.' : undefined}>
                <TextField id="bmc-user" size="small" value={user} onChange={e => setUser(e.target.value)} autoComplete="off" sx={{ width: 260 }} />
              </Field>
              <Field id="bmc-password" label="Password" help={`Stored in the Secret ${secretName}, which nobody can read from here.`}>
                <TextField id="bmc-password" size="small" type="password" value={password} onChange={e => setPassword(e.target.value)} autoComplete="new-password" sx={{ width: 260 }} />
              </Field>
              <Field id="bmc-secret" label="Secret" field="spec.bmc.credentialsSecretName" problem={bad('bmc.credentialsSecretName')}>
                <TextInput id="bmc-secret" value={spec.bmc.credentialsSecretName} onChange={x => setBmc({ credentialsSecretName: x ?? '' })} mono />
              </Field>
              <Check label="Accept any certificate" help="Most management controllers come with a certificate nobody signed. Then somebody in your network could pretend to be it." checked={!!spec.bmc.insecureSkipVerify} onChange={x => setBmc({ insecureSkipVerify: x || undefined })} />
            </>
          )}
        </FormSection>
        <FormSection title="Maintenance">
          <Check label="Keep it out of pools" help="A node that runs on it stays until you release it." checked={!!spec.maintenance} onChange={x => set({ maintenance: x || undefined })} />
        </FormSection>
      </Panel>
      {diskMoved && target.disk && (
        <Notice tone="err" title={`${target.disk.name} will be erased instead`}>
          The host is approved already: as soon as a pool takes it, everything on this disk is lost.
        </Notice>
      )}
      <SaveBar problems={problems} reason={v.permissions.manageHosts === false ? HOST_REASON : same ? 'Nothing changed yet.' : null}>
        {off => (
          <Box sx={{ display: 'flex', gap: 1 }}>
            <Action variant="contained" reason={off} onClick={save}>
              Review the change
            </Action>
            <LinkAction to={back} variant="text">
              Cancel
            </LinkAction>
          </Box>
        )}
      </SaveBar>
    </>
  );
}
