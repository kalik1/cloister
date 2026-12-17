/* The tabs of the settings that change the CloisterConfig: defaults, networks, the metal service. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { defaultVersion, endpointChoices, NETWORK_DEFAULTS, offeredVersions } from '../../model/clusterSpec';
import { firstOverlap } from '../../model/clusterSpecCidr';
import { configToEdit } from '../../model/clusterSpecConfig';
import { count } from '../../model/format';
import { titleOf } from '../../model/names';
import { EndpointType, HostedCluster, MetalConfig } from '../../model/types';
import { clusterHref, mediaHref } from '../../shell/nav';
import { Column, DataTable } from '../../ui/DataTable';
import { Field, ListInput, RadioRows, TextInput } from '../../ui/form';
import { KV, Mono, Notice, Panel, RLink } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { Check, Pick, Stepper } from '../pools/controls';
import { Lines } from '../pools/PoolForm';
import { StorageClassPick } from '../pools/SchemaForm';
import { ConfigTab } from './ConfigTab';

export function DefaultsTab() {
  const v = useCloister();
  const newest = offeredVersions(v.config)[0];
  return (
    <ConfigTab title="What a new cluster starts with">
      {f => (
        <>
          <Field id="def-version" label="Kubernetes version" field="spec.defaults.kubernetesVersion" problem={f.bad('defaults.kubernetesVersion')} help={f.spec.defaults?.kubernetesVersion ? undefined : `Now: ${defaultVersion(v.config) || 'not known yet'}.`}>
            <Pick id="def-version" label="Kubernetes version" width={300} value={f.spec.defaults?.kubernetesVersion} onChange={x => f.set('defaults.kubernetesVersion', x)} empty={`The newest${newest ? ` (${newest})` : ''}`} options={offeredVersions(v.config).map(x => ({ value: x, label: x }))} />
          </Field>
          <Field id="def-class" label="Storage class" field="spec.defaults.storageClassName" help="For etcd and its snapshots. Fast local disks are best.">
            <StorageClassPick id="def-class" label="Storage class" value={f.spec.defaults?.storageClassName} onChange={x => f.set('defaults.storageClassName', x)} />
          </Field>
          <Field label="Address of the API" field="spec.defaults.endpoint">
            <RadioRows<EndpointType>
              name="def-endpoint"
              label="Address of the API"
              value={f.spec.defaults?.endpoint ?? 'NodePort'}
              onChange={x => f.set('defaults.endpoint', x)}
              choices={endpointChoices(v.config?.status?.platform, { ...configToEdit(v.config), spec: f.spec }, '').map(c => ({ value: c.type, title: c.title, text: c.text, reason: c.reason }))}
            />
          </Field>
          <Field id="def-ssh" label="SSH keys" field="spec.defaults.sshAuthorizedKeys" problem={f.bad('defaults.sshAuthorizedKeys')} help="Filled in for every new pool and boot media; you can take them out there. Public keys, one per line.">
            <Lines id="def-ssh" label="SSH keys" value={f.spec.defaults?.sshAuthorizedKeys} onChange={x => f.set('defaults.sshAuthorizedKeys', x)} placeholder="ssh-ed25519 AAAA... name" />
          </Field>
        </>
      )}
    </ConfigTab>
  );
}

const networksOf = (c: HostedCluster) => ({ ...NETWORK_DEFAULTS, ...c.spec.networking });

export function NetworkTab() {
  const t = useTokens();
  const v = useCloister();
  const p = v.config?.status?.platform;
  const meets = (c: HostedCluster) => firstOverlap(networksOf(c).podCIDR, p?.managementCIDRs ?? []) ?? firstOverlap(networksOf(c).serviceCIDR, p?.managementCIDRs ?? []);
  const cols: Column<HostedCluster>[] = [
    { id: 'name', header: 'Cluster', sort: titleOf, cell: c => <RLink to={clusterHref(c.metadata.name)}>{titleOf(c)}</RLink> },
    { id: 'pods', header: 'Pods', sort: c => networksOf(c).podCIDR, cell: c => <Mono>{networksOf(c).podCIDR}</Mono> },
    { id: 'services', header: 'Services', sort: c => networksOf(c).serviceCIDR, cell: c => <Mono>{networksOf(c).serviceCIDR}</Mono> },
    { id: 'plugin', header: 'Plugin', minWidth: 560, cell: c => networksOf(c).cni },
    { id: 'check', header: 'Check', minWidth: 640, cell: c => (meets(c) ? <StateLabel tone="warn">Overlaps {meets(c)}</StateLabel> : <StateLabel tone="ok">Apart from this cluster</StateLabel>) },
  ];
  return (
    <>
      <ConfigTab title="Networks and addresses">
        {f => (
          <>
            <Field label="Networks of this cluster" field="status.platform.managementCIDRs" help="Found by Cloister. No node that runs in this cluster reaches them, and no hosted cluster may use them for itself.">
              <Box sx={{ py: 0.75, display: 'flex', gap: 1.5, flexWrap: 'wrap' }}>{p?.managementCIDRs?.length ? p.managementCIDRs.map(x => <Mono key={x}>{x}</Mono>) : 'Not found yet'}</Box>
            </Field>
            <Field id="net-mgmt" label="More networks to keep away from" field="spec.managementCIDRs" problem={f.bad('managementCIDRs')} help="What Cloister cannot see by itself: a second network, a storage network, the remote control of your servers.">
              <ListInput id="net-mgmt" value={f.spec.managementCIDRs} onChange={x => f.set('managementCIDRs', x)} placeholder="10.50.0.0/16, then Enter" />
            </Field>
            <Field id="net-node" label="Address for node ports" field="spec.nodeAddress" problem={f.bad('nodeAddress')} help="Where people and nodes reach hosted API servers on a port of this cluster. A virtual IP in front of the nodes is best.">
              <TextInput id="net-node" value={f.spec.nodeAddress} onChange={x => f.set('nodeAddress', x)} placeholder={p?.nodeAddress ?? '192.0.2.10'} mono width={260} />
            </Field>
            <Field id="net-domain" label="Domain" field="spec.ingressDomain" problem={f.bad('ingressDomain')} help={`Clusters published by name get api.<name>.<domain>. Its names must lead to Traefik.${p?.k4all ? " Empty: k4all's domain." : ''}`}>
              <TextInput id="net-domain" value={f.spec.ingressDomain} onChange={x => f.set('ingressDomain', x)} placeholder={p?.ingressDomain ?? 'apps.example.org'} mono />
            </Field>
          </>
        )}
      </ConfigTab>
      <Panel title="Networks of the hosted clusters" dense>
        <DataTable label="Networks of the hosted clusters" rows={v.clusters.items} columns={cols} rowKey={c => c.metadata.name} empty={<Box sx={{ p: 2, color: t.muted }}>No hosted clusters yet.</Box>} />
        <Box sx={{ px: 2, py: 1, fontSize: t.type.small, color: t.muted }}>Two hosted clusters may use the same addresses: they do not see each other.</Box>
      </Panel>
    </>
  );
}

const STREAMS: { value: NonNullable<MetalConfig['stream']>; title: string; text: string }[] = [
  { value: 'stable', title: 'Stable', text: 'What nearly everybody should run.' },
  { value: 'testing', title: 'Testing', text: 'What becomes stable in about two weeks.' },
  { value: 'next', title: 'Next', text: 'New major versions first. For very new hardware.' },
];

export function MetalTab() {
  const v = useCloister();
  const st = v.config?.status;
  const on = !!v.config?.spec?.metal?.enabled;
  const trouble = st?.conditions?.find(c => /metal|boot/i.test(c.type) && c.status === 'False');
  return (
    <>
      {on && (
        <Panel title="The boot server now">
          <KV
            rows={[
              ['State', <StateLabel key="s" tone={st?.bootURL ? 'ok' : trouble ? 'warn' : 'move'} wrap>{st?.bootURL ? 'Running' : trouble?.message ?? 'Starting'}</StateLabel>],
              ['Machines reach it at', st?.bootURL ? <Mono key="u">{st.bootURL}</Mono> : 'Not known yet'],
              ['Boot media', <RLink key="m" to={mediaHref()}>{v.media.items.length ? count(v.media.items.length, 'boot media', 'boot media') : 'Make the first one'}</RLink>],
            ]}
          />
        </Panel>
      )}
      <ConfigTab title="Physical machines">
        {f => {
          const m = f.spec.metal;
          return (
            <>
              <Check label="Run the metal service" help="A boot server that makes ISO and network boot media, and talks to the machines that start from them. It keeps about 1 GB per system image on a volume." checked={!!m?.enabled} onChange={x => f.set('metal.enabled', x || undefined)} />
              {m?.enabled && (
                <>
                  <Field id="metal-url" label="Address for machines" field="spec.metal.externalURL" problem={f.bad('metal.externalURL')} help="Machines must reach it from their network. Empty: the node address and the port of its Service.">
                    <TextInput id="metal-url" value={m.externalURL} onChange={x => f.set('metal.externalURL', x)} placeholder="https://192.0.2.10:30443" mono />
                  </Field>
                  <Field id="metal-hours" label="Hours a boot media works" field="spec.metal.mediaLifetimeHours" problem={f.bad('metal.mediaLifetimeHours')} help={`${Math.round(((m.mediaLifetimeHours ?? 168) / 24) * 10) / 10} days, unless the media says another time.`}>
                    <Stepper id="metal-hours" label="Hours a boot media works" value={m.mediaLifetimeHours ?? 168} min={1} max={8760} onChange={x => f.set('metal.mediaLifetimeHours', x)} />
                  </Field>
                  <Field label="Fedora CoreOS" field="spec.metal.stream">
                    <RadioRows name="metal-stream" label="Stream of Fedora CoreOS" value={m.stream ?? 'stable'} onChange={x => f.set('metal.stream', x)} choices={STREAMS} />
                  </Field>
                </>
              )}
              {!m?.enabled && on && <Notice tone="warn">Machines that joined keep working. Nothing can enrol, be wiped or come back until it runs again.</Notice>}
            </>
          );
        }}
      </ConfigTab>
    </>
  );
}
