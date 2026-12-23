/*
 * Every field of a HostedCluster (operator/api HostedClusterSpec), in
 * folded sections that say what is set while closed. Used by the
 * new-cluster flow and by "Edit cluster" (`existing` locks what Kubernetes
 * refuses to change later, and says why).
 */

import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import React from 'react';
import { useCloister } from '../../api/context';
import { DEFAULT_MAX_LOAD_BALANCERS, endpointChoices, managementRanges, NETWORK_DEFAULTS, offeredVersions, sharedRanges, uniqueRanges } from '../../model/clusterSpec';
import { count, listWords } from '../../model/format';
import { headlampBlock } from '../../model/headlamp';
import { outsidePools } from '../../model/isolation';
import { FieldProblem, problemOf } from '../../model/poolSpec';
import { setAt } from '../../model/schemaForm';
import { CNIType, EndpointType, HostedCluster, HostedClusterSpec, NodePool, PlatformStatus } from '../../model/types';
import { currentVersion, upgradeTargets } from '../../model/version';
import { hrefFor } from '../../shell/nav';
import { Field, KeyValueInput, ListInput, RadioRows, TextInput } from '../../ui/form';
import { Action, Notice, Panel, RLink } from '../../ui/kit';
import { Amount, Check, Pick, Stepper } from '../pools/controls';
import { StorageClassPick } from '../pools/SchemaForm';
import { useNetworks, useRuntimeClasses } from '../pools/useNetworks';
import { Fold } from './Fold';
import { LanReach } from './LanReach';
import { Component, Subjects, Tolerations } from './parts';

export interface ClusterFormProps {
  value: HostedCluster;
  onChange: (c: HostedCluster) => void;
  problems: FieldProblem[];
  /** The pools of a cluster that does not exist yet; else those found for it. */
  pools?: NodePool[];
  /** An existing cluster: its networks, its volumes and its provider are fixed. */
  existing?: boolean;
  /** Sections the caller shows in another place (the simple steps of the new-cluster flow). */
  without?: ('about' | 'endpoint')[];
  /** Why the reader cannot change what protects this cluster (the control plane, the address, the isolation), or null. */
  guarded?: string | null;
}

/** The state of the network wall in a few words, for the closed section. */
function wallWords(s: HostedClusterSpec, outside: ReturnType<typeof outsidePools>, platform: PlatformStatus | undefined): string {
  if (outside.all) return 'This cluster does not limit the network of its nodes';
  if (s.isolation?.networkPolicies === false) return 'Not isolated on the network';
  if (platform && !platform.networkPolicyEngine) return 'Nothing here enforces its network rules';
  return outside.pools.length ? 'Nodes that run here cannot reach this cluster' : 'Nodes cannot reach this cluster';
}

const FIXED = 'Fixed when the cluster was created.';
const FIXED_ADDRESS = 'The nodes know the API by the address the cluster was created with.';

export function ClusterForm({ value, onChange, problems, pools, existing, without = [], guarded }: ClusterFormProps) {
  const v = useCloister();
  const nets = useNetworks();
  const runtimes = useRuntimeClasses();
  const s = value.spec;
  const set = (path: string, x: unknown) => onChange({ ...value, spec: setAt(s, path.split('.'), x) as HostedClusterSpec });
  const bad = (f: string) => problemOf(problems, f);
  const within = (...prefix: string[]) => problems.filter(p => !p.warn && prefix.some(f => p.field === f || p.field.startsWith(`${f}.`))).length;
  const platform = v.config?.status?.platform;
  const snaps = s.etcd?.snapshots;
  const net = { ...NETWORK_DEFAULTS, ...s.networking };
  const people = (s.access?.admins?.length ?? 0) + (s.access?.viewers?.length ?? 0);
  const quota = s.isolation?.quota;
  const its = pools ?? v.pools.items.filter(p => p.spec.clusterName === value.metadata.name);
  return (
    <Panel dense>
      {!without.includes('about') && (
        <Fold title="Name and version" summary={[s.displayName, s.kubernetesVersion].filter(Boolean).join(', ')} problems={within('displayName', 'description', 'kubernetesVersion')} initial>
          <AboutFields value={value} onChange={onChange} problems={problems} existing={existing} />
        </Fold>
      )}
      <Fold
        title="Control plane"
        summary={`${count(s.controlPlane?.replicas ?? 1, 'replica')}${s.controlPlane?.oidc ? ', people sign in with OIDC' : ''}`}
        problems={within('controlPlane')}
        locked={guarded}
      >
        <Field id="cp-replicas" label="Replicas" field="spec.controlPlane.replicas" problem={bad('controlPlane.replicas')} help="Each runs the API server, the controller manager and the scheduler. With two or more, the loss of a node of this cluster does not stop the API.">
          <Stepper id="cp-replicas" label="Control plane replicas" value={s.controlPlane?.replicas ?? 1} onChange={x => set('controlPlane.replicas', x)} min={1} max={5} />
        </Field>
        <Component title="API server" path="controlPlane.apiServer" value={s.controlPlane?.apiServer} onChange={x => set('controlPlane.apiServer', x)} bad={bad} />
        <Component title="Controller manager" path="controlPlane.controllerManager" value={s.controlPlane?.controllerManager} onChange={x => set('controlPlane.controllerManager', x)} bad={bad} />
        <Component title="Scheduler" path="controlPlane.scheduler" value={s.controlPlane?.scheduler} onChange={x => set('controlPlane.scheduler', x)} bad={bad} />
        <Field id="cp-sans" label="More names for the API server" field="spec.controlPlane.extraCertSANs" problem={bad('controlPlane.extraCertSANs')} help="Names or addresses people use besides the endpoint. Its certificate is valid for them too.">
          <ListInput id="cp-sans" value={s.controlPlane?.extraCertSANs} onChange={x => set('controlPlane.extraCertSANs', x)} placeholder="api.example.org, then Enter" />
        </Field>
        <Field id="cp-selector" label="Nodes of this cluster that may run it" field="spec.controlPlane.nodeSelector" help="Labels a node needs. Empty: any node.">
          <KeyValueInput id="cp-selector" value={s.controlPlane?.nodeSelector} onChange={x => set('controlPlane.nodeSelector', x)} keyLabel="Label" />
        </Field>
        <Field id="cp-tolerations" label="Tolerations" field="spec.controlPlane.tolerations">
          <Tolerations value={s.controlPlane?.tolerations} onChange={x => set('controlPlane.tolerations', x)} />
        </Field>
      </Fold>
      <Fold title="Sign-in (OIDC)" summary={s.controlPlane?.oidc ? s.controlPlane.oidc.issuerURL || 'On' : 'Off: people use kubeconfigs from this console'} problems={within('controlPlane.oidc')} locked={guarded}>
        <Check label="Let people sign in with an identity provider" help="Such as Keycloak, Dex, Entra ID or Google. They get no rights by it: give them roles inside the hosted cluster." checked={!!s.controlPlane?.oidc} onChange={x => set('controlPlane.oidc', x ? { issuerURL: '', clientID: '' } : undefined)} />
        {s.controlPlane?.oidc && (
          <>
            {(
              [
                ['issuerURL', 'Issuer', 'https://id.example.org/realms/main', 'Its address, exactly as in its tokens.'],
                ['clientID', 'Client ID', 'kubernetes', undefined],
                ['usernameClaim', 'Claim with the user name', 'email', undefined],
                ['usernamePrefix', 'Prefix of user names', 'oidc:', 'Keeps them apart from other users of the hosted cluster.'],
                ['groupsClaim', 'Claim with the groups', 'groups', undefined],
                ['groupsPrefix', 'Prefix of groups', 'oidc:', undefined],
              ] as const
            ).map(([k, label, hint, help]) => (
              <Field key={k} id={`oidc-${k}`} label={label} field={`spec.controlPlane.oidc.${k}`} problem={bad(`controlPlane.oidc.${k}`)} help={help}>
                {/* The two required ones stay in the object while empty: the API needs them there. */}
                <TextInput id={`oidc-${k}`} value={s.controlPlane?.oidc?.[k]} placeholder={hint} mono onChange={x => onChange({ ...value, spec: { ...s, controlPlane: { ...s.controlPlane, oidc: { ...s.controlPlane!.oidc!, [k]: x ?? (k === 'issuerURL' || k === 'clientID' ? '' : undefined) } } } })} />
              </Field>
            ))}
          </>
        )}
      </Fold>
      <Fold title="etcd and snapshots" summary={`${count(s.etcd?.replicas ?? 1, 'member')} of ${s.etcd?.size ?? '4Gi'}, ${snaps?.enabled ? `snapshots ${snaps.schedule ?? '0 */6 * * *'}` : 'no snapshots'}`} problems={within('etcd')}>
        <Field id="etcd-replicas" label="Members" field="spec.etcd.replicas" problem={bad('etcd.replicas')} help={existing ? FIXED : 'Three survive the loss of one, five of two. One is enough for tests: while it restarts, the API waits.'}>
          <Pick id="etcd-replicas" label="etcd members" width={180} disabled={existing} value={String(s.etcd?.replicas ?? 1)} onChange={x => set('etcd.replicas', Number(x))} options={['1', '3', '5'].map(x => ({ value: x, label: x }))} />
        </Field>
        <Field id="etcd-size" label="Volume of each member" field="spec.etcd.size" problem={bad('etcd.size')} help={existing ? FIXED : 'etcd holds the objects of the hosted cluster, not its data. 4Gi is enough for most.'}>
          {existing ? <TextInput id="etcd-size" value={s.etcd?.size ?? '4Gi'} onChange={() => undefined} disabled mono width={130} /> : <Amount id="etcd-size" label="Volume of each member" value={s.etcd?.size} onChange={x => set('etcd.size', x)} placeholder="4Gi" presets={['4Gi', '8Gi', '16Gi']} />}
        </Field>
        <Field id="etcd-class" label="Storage class" field="spec.etcd.storageClassName" help={existing ? FIXED : 'Fast local disks are best: etcd writes each change to disk before it answers.'}>
          {existing ? <TextInput id="etcd-class" value={s.etcd?.storageClassName ?? 'Default'} onChange={() => undefined} disabled mono /> : <StorageClassPick id="etcd-class" label="Storage class of etcd" value={s.etcd?.storageClassName} onChange={x => set('etcd.storageClassName', x)} fallback={v.config?.spec?.defaults?.storageClassName} />}
        </Field>
        <Component title="etcd" path="etcd" value={s.etcd?.resources ? { resources: s.etcd.resources } : undefined} onChange={x => set('etcd.resources', x?.resources)} bad={bad} flags={false} />
        <Check label="Take snapshots" help="Copies of etcd on a volume of this cluster: what you restore from after a mistake. They do not hold the data of the workloads." checked={!!snaps?.enabled} onChange={x => set('etcd.snapshots.enabled', x || undefined)} />
        {snaps?.enabled && (
          <>
            <Field id="snap-schedule" label="When" field="spec.etcd.snapshots.schedule" problem={bad('etcd.snapshots.schedule')} help="Minute, hour, day, month, weekday, in UTC.">
              <Box sx={{ display: 'flex', gap: 1, flexWrap: 'wrap', alignItems: 'center' }}>
                <TextInput id="snap-schedule" value={snaps.schedule} placeholder="0 */6 * * *" onChange={x => set('etcd.snapshots.schedule', x)} mono width={180} />
                {(
                  [
                    ['0 * * * *', 'Every hour'],
                    ['0 */6 * * *', 'Every 6 hours'],
                    ['0 2 * * *', 'Every night'],
                  ] as const
                ).map(([c, label]) => (
                  <Action key={c} variant="text" aria-pressed={(snaps.schedule ?? '0 */6 * * *') === c} onClick={() => set('etcd.snapshots.schedule', c)}>
                    {label}
                  </Action>
                ))}
              </Box>
            </Field>
            <Field id="snap-keep" label="How many to keep" field="spec.etcd.snapshots.keep" problem={bad('etcd.snapshots.keep')}>
              <Stepper id="snap-keep" label="Snapshots to keep" value={snaps.keep ?? 8} onChange={x => set('etcd.snapshots.keep', x)} min={1} max={100} />
            </Field>
            <Field id="snap-size" label="Their volume" field="spec.etcd.snapshots.size" problem={bad('etcd.snapshots.size')}>
              <Amount id="snap-size" label="Volume of the snapshots" value={snaps.size} onChange={x => set('etcd.snapshots.size', x)} placeholder="5Gi" presets={['5Gi', '10Gi', '20Gi']} />
            </Field>
            <Field id="snap-class" label="Its storage class" field="spec.etcd.snapshots.storageClassName" help="A class on other disks than etcd's survives the loss of those.">
              <StorageClassPick id="snap-class" label="Storage class of the snapshots" value={snaps.storageClassName} onChange={x => set('etcd.snapshots.storageClassName', x)} fallback={v.config?.spec?.defaults?.storageClassName} />
            </Field>
          </>
        )}
      </Fold>
      {!without.includes('endpoint') && (
        <Fold title="Address of the API" summary={endpointChoices(platform, v.config, value.metadata.name).find(c => c.type === (s.endpoint?.type ?? 'NodePort'))?.title} problems={within('endpoint')} locked={guarded}>
          <EndpointFields value={value} onChange={onChange} problems={problems} existing={existing} />
        </Fold>
      )}
      <Fold title="Networks" summary={`pods ${net.podCIDR}, services ${net.serviceCIDR}, ${net.cni}`} problems={within('networking')}>
        <NetworkFields value={value} onChange={onChange} problems={problems} existing={existing} />
      </Fold>
      <Fold
        title="Isolation"
        summary={[wallWords(s, outsidePools(its, v.providers.items), platform), quota && Object.keys(quota).length ? 'with a quota' : 'no quota'].join(', ')}
        problems={within('isolation')}
        locked={guarded}
      >
        <Check label="Keep its nodes away from this cluster" help="For nodes that run here: the pods, Services and nodes of this cluster stay out of their reach. They keep their own API server, DNS and the internet." checked={s.isolation?.networkPolicies !== false} onChange={x => set('isolation.networkPolicies', x ? undefined : false)} />
        {s.isolation?.networkPolicies !== false && <LanReach value={s} pools={its} onChange={x => onChange({ ...value, spec: x })} />}
        {s.isolation?.networkPolicies === false && (
          <Notice tone="err" title="Nothing keeps the nodes apart on the network">
            Whoever controls a node can reach every pod and Service of this cluster that has no policy of its own.
          </Notice>
        )}
        <Field id="iso-blocked" label="Networks nodes here may not reach" field="spec.isolation.blockedCIDRs" problem={bad('isolation.blockedCIDRs')} help={`Your LAN, your storage. Always blocked: ${listWords(managementRanges(v.config)) || "this cluster's own networks"}.`}>
          <ListInput id="iso-blocked" value={s.isolation?.blockedCIDRs} onChange={x => set('isolation.blockedCIDRs', x)} placeholder="192.168.0.0/16, then Enter" options={['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '169.254.0.0/16']} />
        </Field>
        <Field id="iso-allowed" label="Exceptions" field="spec.isolation.allowedCIDRs" problem={bad('isolation.allowedCIDRs')} help="Addresses inside the blocked networks that they may reach, such as a registry.">
          <ListInput id="iso-allowed" value={s.isolation?.allowedCIDRs} onChange={x => set('isolation.allowedCIDRs', x)} placeholder="192.168.6.10/32, then Enter" />
        </Field>
        <Check label="Accept nodes that share this cluster's kernel" help="Needed for pools of the Pods provider. Who breaks out of such a node is on a node of this cluster: only for people you trust." checked={!!s.isolation?.allowSharedKernel} onChange={x => set('isolation.allowSharedKernel', x || undefined)} />
        <Field id="iso-networks" label="Other networks for its node VMs" field="spec.isolation.allowedNetworks" problem={bad('isolation.allowedNetworks')} help="Network attachments of this cluster, as namespace/name. A pool of virtual machines can put its nodes on one of them; any other is refused. Empty: only the pod network.">
          <ListInput id="iso-networks" value={s.isolation?.allowedNetworks} onChange={x => set('isolation.allowedNetworks', x)} options={nets.names} placeholder={nets.state === 'some' ? 'Choose one, or type namespace/name and press Enter' : 'namespace/name, then Enter'} />
        </Field>
        {(s.isolation?.allowedNetworks?.length ?? 0) > 0 && (
          <Notice tone="warn" title="Network policies do not bind these networks">
            A node on one of them reaches whatever that network reaches, whatever is closed above. Allow only networks that were made for this cluster.
          </Notice>
        )}
        <Field id="iso-runtimes" label="Runtime classes for its node pods" field="spec.isolation.allowedRuntimeClasses" problem={bad('isolation.allowedRuntimeClasses')} help="A runtime class can loosen what holds a node pod, or bring it onto nodes that are reserved. A pool of the Pods provider can name one of them; any other is refused. Empty: only the default runtime.">
          <ListInput id="iso-runtimes" value={s.isolation?.allowedRuntimeClasses} onChange={x => set('isolation.allowedRuntimeClasses', x)} options={runtimes.names} placeholder={runtimes.state === 'some' ? 'Choose one, or type its name and press Enter' : 'Name of a RuntimeClass, then Enter'} />
        </Field>
        <Field id="quota-cpu" label="Quota: CPUs" field="spec.isolation.quota.cpu" problem={bad('isolation.quota.cpu')} help="The most its nodes may take here, whatever its pools ask for.">
          <TextInput id="quota-cpu" value={quota?.cpu === undefined ? undefined : String(quota.cpu)} onChange={x => set('isolation.quota.cpu', x)} placeholder="No limit" mono width={130} />
        </Field>
        <Field id="quota-memory" label="Quota: memory" field="spec.isolation.quota.memory" problem={bad('isolation.quota.memory')}>
          <Amount id="quota-memory" label="Quota: memory" value={quota?.memory === undefined ? undefined : String(quota.memory)} onChange={x => set('isolation.quota.memory', x)} placeholder="No limit" presets={['16Gi', '32Gi', '64Gi']} />
        </Field>
        <Field id="quota-storage" label="Quota: disks" field="spec.isolation.quota.storage" problem={bad('isolation.quota.storage')}>
          <Amount id="quota-storage" label="Quota: disks" value={quota?.storage === undefined ? undefined : String(quota.storage)} onChange={x => set('isolation.quota.storage', x)} placeholder="No limit" presets={['100Gi', '500Gi', '1Ti']} />
        </Field>
        <Field id="quota-nodes" label="Quota: nodes" field="spec.isolation.quota.nodes" problem={bad('isolation.quota.nodes')}>
          <TextField id="quota-nodes" size="small" type="number" value={quota?.nodes ?? ''} placeholder="No limit" inputProps={{ min: 0 }} onChange={e => set('isolation.quota.nodes', e.target.value === '' ? undefined : parseInt(e.target.value, 10))} sx={{ width: 130 }} />
        </Field>
      </Fold>
      <Fold
        title="Add-ons"
        summary={listWords([s.addons?.metricsServer !== false ? 'metrics server' : '', s.addons?.loadBalancer ? 'load balancer' : '', s.addons?.localStorage ? 'local storage' : '', s.addons?.manifests?.length ? count(s.addons.manifests.length, 'manifest') : ''].filter(Boolean)) || 'None'}
        problems={within('addons')}
      >
        <Check label="Metrics server" help="kubectl top, and pods that scale with their load." checked={s.addons?.metricsServer !== false} onChange={x => set('addons.metricsServer', x ? undefined : false)} />
        <Check label="Load balancer" help="Services of type LoadBalancer in the hosted cluster get an address here. It works through virtual machine nodes." checked={!!s.addons?.loadBalancer} onChange={x => set('addons.loadBalancer', x || undefined)} reason={platform && !platform.loadBalancer && !s.addons?.loadBalancer ? 'This cluster has no load balancer to take addresses from.' : null} />
        {s.addons?.loadBalancer && (
          <Field id="addons-max-lb" label="Services with an address, at most" field="spec.addons.maxLoadBalancers" problem={bad('addons.maxLoadBalancers')} help="The addresses come from a pool that every hosted cluster shares: the limit keeps one cluster from taking them all. More Services than that wait without an address.">
            <Stepper id="addons-max-lb" label="Services with an address, at most" value={s.addons.maxLoadBalancers ?? DEFAULT_MAX_LOAD_BALANCERS} onChange={x => set('addons.maxLoadBalancers', x)} min={0} max={1000} />
          </Field>
        )}
        <Check label="Local storage" help="A storage class on the nodes' own disks. The data goes when its node is replaced." checked={!!s.addons?.localStorage} onChange={x => set('addons.localStorage', x || undefined)} />
        <Field id="addons-manifests" label="Your manifests" field="spec.addons.manifests" problem={bad('addons.manifests')} help={`ConfigMaps in the namespace cloister-${value.metadata.name || '<name>'} whose values are YAML: Cloister keeps them applied in the hosted cluster.`}>
          <ListInput id="addons-manifests" value={s.addons?.manifests?.map(m => m.configMapName)} onChange={x => set('addons.manifests', x?.map(configMapName => ({ configMapName })))} placeholder="Name of a ConfigMap, then Enter" />
        </Field>
      </Fold>
      <Fold
        title="People"
        summary={[people ? `${count(people, 'person or group', 'people or groups')} of this cluster` : 'Only administrators of this cluster', s.access?.listInHeadlamp ? 'listed in Headlamp' : ''].filter(Boolean).join(', ')}
        problems={within('access')}
      >
        <Field label="Administrators" field="spec.access.admins" problem={bad('access.admins')} help="They manage its pools, and can download an administrator's kubeconfig. They get no rights on this cluster.">
          <Subjects value={s.access?.admins} onChange={x => set('access.admins', x)} />
        </Field>
        <Field label="Readers" field="spec.access.viewers" problem={bad('access.viewers')} help="They see the cluster and can download a read-only kubeconfig.">
          <Subjects value={s.access?.viewers} onChange={x => set('access.viewers', x)} />
        </Field>
        <Check
          label="List it in Headlamp, next to this cluster"
          help="Headlamp then has it in its own list of clusters, with every page it has for this one. It is given no credential: people sign in to it with their token of this cluster, and do in it what their role here allows."
          checked={!!s.access?.listInHeadlamp}
          onChange={x => set('access.listInHeadlamp', x || undefined)}
          reason={s.access?.listInHeadlamp ? null : headlampBlock(value.metadata.name, v.config)}
        />
      </Fold>
      <Fold title="Safety" summary={[s.deletionProtection ? 'Protected from deletion' : 'It can be deleted', s.paused ? 'paused' : ''].filter(Boolean).join(', ')}>
        <Check label="Protect it from deletion" help="Deleting the cluster is refused, here and from kubectl, until somebody turns this off." checked={!!s.deletionProtection} onChange={x => set('deletionProtection', x || undefined)} />
        <Check label="Pause" help={existing ? 'What runs keeps running; Cloister changes nothing until you resume it.' : 'Store it without building it. It starts when you resume it.'} checked={!!s.paused} onChange={x => set('paused', x || undefined)} />
        {s.infrastructureProvider && (
          <Field label="Infrastructure" field="spec.infrastructureProvider" help={existing ? FIXED : 'It follows from where the nodes run: an external provider owns the whole cluster.'}>
            <Box sx={{ py: 0.75 }}>{s.infrastructureProvider}</Box>
          </Field>
        )}
      </Fold>
    </Panel>
  );
}

type PartProps = Omit<ClusterFormProps, 'without'>;

export function AboutFields({ value, onChange, problems, existing }: PartProps) {
  const v = useCloister();
  const s = value.spec;
  const set = (k: 'displayName' | 'description' | 'kubernetesVersion', x: string | undefined) => onChange({ ...value, spec: setAt(s, [k], x) as HostedClusterSpec });
  const offered = offeredVersions(v.config);
  const now = currentVersion(value);
  // An upgrade moves one minor at a time: only those steps are offered for a cluster that runs.
  const versions = existing ? [...new Set([s.kubernetesVersion, now, ...upgradeTargets(now, offered).map(x => x.version)])].filter(Boolean) : offered.length ? offered : s.kubernetesVersion ? [s.kubernetesVersion] : [];
  return (
    <>
      <Field id="display-name" label="Title" field="spec.displayName" problem={problemOf(problems, 'displayName')} help="What people read. Empty: the name.">
        <TextInput id="display-name" value={s.displayName} onChange={x => set('displayName', x)} placeholder="Team Blue" />
      </Field>
      <Field id="description" label="Description" field="spec.description" problem={problemOf(problems, 'description')}>
        <TextField id="description" size="small" multiline minRows={2} fullWidth value={s.description ?? ''} onChange={e => set('description', e.target.value || undefined)} sx={{ maxWidth: 640 }} />
      </Field>
      <Field id="version" label="Kubernetes version" field="spec.kubernetesVersion" problem={problemOf(problems, 'kubernetesVersion')} help={existing ? 'Up one minor version at a time, never down. The cluster page has an upgrade plan.' : undefined}>
        {versions.length ? <Pick id="version" label="Kubernetes version" width={220} value={s.kubernetesVersion} onChange={x => x && set('kubernetesVersion', x)} options={versions.map(x => ({ value: x, label: x }))} /> : <TextInput id="version" value={s.kubernetesVersion} onChange={x => onChange({ ...value, spec: { ...s, kubernetesVersion: x ?? '' } })} placeholder="v1.34.2" mono width={220} />}
      </Field>
    </>
  );
}

export function EndpointFields({ value, onChange, problems, existing }: PartProps) {
  const v = useCloister();
  const s = value.spec;
  const e = s.endpoint ?? {};
  const type = e.type ?? 'NodePort';
  const set = (k: string, x: unknown) => onChange({ ...value, spec: setAt(s, ['endpoint', k], x) as HostedClusterSpec });
  const bad = (f: string) => problemOf(problems, `endpoint.${f}`);
  const choices = endpointChoices(v.config?.status?.platform, v.config, value.metadata.name);
  return (
    <>
      <RadioRows
        name="endpoint"
        label="Address of the API"
        value={type}
        // The fields of one kind mean nothing to another: the operator refuses them.
        onChange={(x: EndpointType) => onChange({ ...value, spec: { ...s, endpoint: { type: x } } })}
        choices={choices.map(c => ({ value: c.type, title: c.title, text: c.text, reason: existing ? (c.type === type ? null : FIXED_ADDRESS) : c.reason }))}
      />
      {bad('type') && <Notice tone="err" sx={{ mt: 1 }}>{bad('type')}</Notice>}
      {type === 'Passthrough' && (
        <Field id="endpoint-hostname" label="Name" field="spec.endpoint.hostname" problem={bad('hostname')} help="It must lead to Traefik in your DNS.">
          <TextInput id="endpoint-hostname" value={e.hostname} onChange={x => set('hostname', x)} placeholder={`api.${value.metadata.name || '<name>'}.${v.config?.spec?.ingressDomain || v.config?.status?.platform?.ingressDomain || 'example.org'}`} mono disabled={existing} />
        </Field>
      )}
      {type !== 'Passthrough' && (
        <Field id="endpoint-address" label="IP address" field="spec.endpoint.address" problem={bad('address')} help={type === 'NodePort' ? 'Of a node, or a virtual IP in front of them.' : 'One of the load balancer’s pool. Empty: it chooses.'}>
          <TextInput id="endpoint-address" value={e.address} onChange={x => set('address', x)} placeholder={type === 'NodePort' ? v.config?.spec?.nodeAddress || v.config?.status?.platform?.nodeAddress || '192.0.2.10' : 'Any free one'} mono width={220} disabled={existing} />
        </Field>
      )}
      {type === 'NodePort' && (
        <Field id="endpoint-port" label="Port" field="spec.endpoint.port" problem={bad('port')} help="From 30000 to 32767.">
          <TextField id="endpoint-port" size="small" type="number" value={e.port || ''} placeholder="Any free one" disabled={existing} onChange={x => set('port', x.target.value === '' ? undefined : parseInt(x.target.value, 10))} sx={{ width: 160 }} />
        </Field>
      )}
      {type === 'LoadBalancer' && (
        <>
          <Field id="endpoint-class" label="Load balancer class" field="spec.endpoint.loadBalancerClass" help="Only when this cluster has more than one load balancer.">
            <TextInput id="endpoint-class" value={e.loadBalancerClass} onChange={x => set('loadBalancerClass', x)} placeholder="Default" mono />
          </Field>
          <Field id="endpoint-allowed" label="Who may reach it" field="spec.endpoint.allowedCIDRs" problem={bad('allowedCIDRs')} help="Networks. Empty: everybody who can reach the address. Include the networks of the nodes.">
            <ListInput id="endpoint-allowed" value={e.allowedCIDRs} onChange={x => set('allowedCIDRs', x)} placeholder="192.168.0.0/16, then Enter" />
          </Field>
        </>
      )}
    </>
  );
}

const CNI: { value: CNIType; title: string; text: string }[] = [
  { value: 'Calico', title: 'Calico', text: 'With network policies inside the hosted cluster. The usual choice.' },
  { value: 'Flannel', title: 'Flannel', text: 'Small and simple, without network policies.' },
  { value: 'None', title: 'None', text: 'You install one yourself. The nodes stay not ready until then.' },
];

function NetworkFields({ value, onChange, problems, existing }: PartProps) {
  const v = useCloister();
  const s = value.spec;
  const n = s.networking ?? {};
  const set = (k: string, x: unknown) => onChange({ ...value, spec: setAt(s, ['networking', k], x) as HostedClusterSpec });
  const bad = (f: string) => problemOf(problems, `networking.${f}`);
  const shared = sharedRanges(s, value.metadata.name, v.clusters.items);
  return (
    <>
      {(
        [
          ['podCIDR', 'Pods', 'Addresses of the pods inside the hosted cluster.'],
          ['serviceCIDR', 'Services', undefined],
          ['dnsDomain', 'Domain', 'The end of every name inside it.'],
        ] as const
      ).map(([k, label, help]) => (
        <Field key={k} id={`net-${k}`} label={label} field={`spec.networking.${k}`} problem={bad(k)} help={existing ? FIXED : help}>
          <TextInput id={`net-${k}`} value={n[k]} onChange={x => set(k, x)} placeholder={NETWORK_DEFAULTS[k]} mono width={220} disabled={existing} />
        </Field>
      ))}
      {!existing && shared.length > 0 && (
        <Notice action={<Action onClick={() => onChange({ ...value, spec: { ...s, networking: { ...n, ...uniqueRanges({ config: v.config, clusters: v.clusters.items }, value.metadata.name) } } })}>Use free ones</Action>}>
          {listWords(shared)} {shared.length === 1 ? 'uses' : 'use'} the same addresses. That works: hosted clusters do not see each other. Choose others only if you want to connect them one day.
        </Notice>
      )}
      <Field label="Network plugin" field="spec.networking.cni">
        <RadioRows name="cni" label="Network plugin" value={n.cni ?? 'Calico'} onChange={x => set('cni', x)} choices={CNI.map(c => ({ ...c, reason: existing && c.value !== (n.cni ?? 'Calico') ? FIXED : null }))} />
      </Field>
      {!existing && (
        <Box>
          <RLink to={hrefFor('settings', 'network')}>Networks of this cluster</RLink>
        </Box>
      )}
    </>
  );
}
