/* One pool: how it is, its machines with their messages, its settings, its history. */

import Box from '@mui/material/Box';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import yaml from 'js-yaml';
import React from 'react';
import { useCloister, useHostedCluster } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { ms, spanWords } from '../../model/format';
import { hostShortage } from '../../model/hosts';
import { machinePhase, poolConditionTone, poolPhase } from '../../model/phase';
import { plain } from '../../model/plain';
import { machineAskRefusal, poolCountWords, poolVersionTargets, rolloutWords, scaleRefusal } from '../../model/poolSpec';
import { summaryRows } from '../../model/schemaForm';
import { MachineStatus, NodePool } from '../../model/types';
import { currentVersion } from '../../model/version';
import { ListProblem, Loading } from '../../shell/Gate';
import { clusterHref, hrefFor, poolHref, providerHref, useNav, workloadLink } from '../../shell/nav';
import { CodeBlock } from '../../ui/Copy';
import { Column, DataTable } from '../../ui/DataTable';
import { Action, Band, Columns, Empty, IconAction, KV, LinkAction, Mono, Notice, Page, Panel, RLink, Stack, When } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { poolReason, providerOf, removeNode, replaceNode, scalePool, upgradePool } from './actions';
import { Events } from './Events';
import { EditPool } from './PoolEditor';
import { PoolMenu } from './PoolMenu';
import { LevelChip, ProviderIcon } from './providers';
import { useEvents } from './useEvents';

const TABS = [
  { id: 'machines', label: 'Machines' },
  { id: 'settings', label: 'Settings' },
  { id: 'edit', label: 'Edit' },
  { id: 'yaml', label: 'YAML' },
];

export function PoolPage({ clusterName, name, tab }: { clusterName: string; name: string; tab?: string }) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const { cluster } = useHostedCluster(clusterName);
  const rights = useClusterRights(clusterName);
  const pool = v.pools.items.find(p => p.spec.clusterName === clusterName && p.metadata.name === name);
  if (!pool)
    return v.pools.loaded ? (
      <Page title={name}>
        <ListProblem list={v.pools} what="the node pools" />
        {!v.pools.error && (
          <Empty icon="mdi:server-network-off" title={`${clusterName} has no pool named ${name}`} action={<LinkAction to={hrefFor('pools')}>All pools</LinkAction>}>
            It may have been deleted.
          </Empty>
        )}
      </Page>
    ) : (
      <Loading label="Reading the pool…" />
    );
  const now = TABS.some(x => x.id === tab) ? tab! : 'machines';
  const ph = poolPhase(pool);
  const provider = providerOf(v, pool);
  const no = poolReason(pool, rights) ?? scaleRefusal(pool);
  const newer = cluster ? poolVersionTargets(pool, cluster, [])[0] : undefined;
  const short = provider?.spec.driver === 'metal' && (pool.status?.readyReplicas ?? 0) < (pool.spec.replicas ?? 1) ? hostShortage(v.hosts.items, pool, provider) : null;
  return (
    <Page
      title={name}
      subtitle={
        <>
          Node pool of <RLink to={clusterHref(clusterName)}>{cluster?.spec.displayName || clusterName}</RLink>
        </>
      }
      actions={
        <>
          <Action icon="mdi:plus-minus-variant" reason={no} onClick={() => scalePool(v, pool)}>
            Scale
          </Action>
          <PoolMenu pool={pool} button />
        </>
      }
    >
      <Band label="The pool now">
        <Box sx={{ display: 'flex', gap: { xs: 2, md: 4 }, flexWrap: 'wrap', alignItems: 'center' }}>
          <Box sx={{ flex: '1 1 260px', minWidth: 0 }}>
            <Box sx={{ fontSize: t.type.title, fontWeight: 600 }}>{poolCountWords(pool)}</Box>
            <StateLabel tone={ph.tone} wrap>
              {ph.word}
              {pool.status?.message ? `. ${plain(pool.status.message)}` : ''}
            </StateLabel>
          </Box>
          <Box sx={{ flex: '0 1 420px', minWidth: 0 }}>
            <KV
              onBand
              labelWidth={130}
              rows={[
                ['Nodes wanted', pool.spec.autoscaling ? `${pool.spec.replicas ?? 1}, follows the load from ${pool.spec.autoscaling.min} to ${pool.spec.autoscaling.max}` : String(pool.spec.replicas ?? 1)],
                ['Up to date', `${pool.status?.upToDateReplicas ?? 0} of ${pool.status?.replicas ?? 0}`],
                ['Version', pool.status?.version || pool.spec.kubernetesVersion || 'Not known yet'],
              ]}
            />
          </Box>
        </Box>
      </Band>
      {pool.spec.paused && <Notice title="The pool is paused">Its nodes run, but nothing changes: no scaling, no repair, no upgrade.</Notice>}
      {short && (
        <Notice tone="warn" title="There are not enough hosts" action={<LinkAction to={hrefFor('hosts')}>See hosts</LinkAction>}>
          {short}
        </Notice>
      )}
      {newer && !pool.metadata.deletionTimestamp && pool.spec.kubernetesVersion && (
        <Notice title={`The control plane runs ${currentVersion(cluster!)}`} action={<Action onClick={() => upgradePool(v, pool)} reason={poolReason(pool, rights)}>Change the version</Action>}>
          This pool is fixed at {pool.spec.kubernetesVersion}.
        </Notice>
      )}
      <Tabs value={now} onChange={(_e, x) => nav.push(poolHref(clusterName, name, x))} variant="scrollable" aria-label="Parts of the pool" sx={{ borderBottom: `1px solid ${t.rule}`, minHeight: 40 }}>
        {TABS.map(x => (
          <Tab key={x.id} value={x.id} label={x.label} id={`pool-tab-${x.id}`} aria-controls="pool-panel" sx={{ textTransform: 'none', minHeight: 40, fontWeight: 600 }} />
        ))}
      </Tabs>
      <Box role="tabpanel" id="pool-panel" aria-labelledby={`pool-tab-${now}`} sx={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
        {now === 'machines' && <Machines pool={pool} />}
        {now === 'settings' && <PoolSettings pool={pool} />}
        {now === 'edit' && <EditPool key={pool.metadata.uid} pool={pool} />}
        {now === 'yaml' && (
          <Panel title="The object in Kubernetes">
            <CodeBlock label="NodePool as YAML" text={yaml.dump({ ...pool, metadata: { ...pool.metadata, managedFields: undefined } }, { skipInvalid: true, noRefs: true, lineWidth: 120 })} maxHeight={720} />
          </Panel>
        )}
      </Box>
    </Page>
  );
}

function Machines({ pool }: { pool: NodePool }) {
  const t = useTokens();
  const v = useCloister();
  const machines = pool.status?.machines ?? [];
  const names = new Set([pool.metadata.name, ...machines.map(m => m.name)]);
  const events = useEvents(pool.metadata.namespace, (_k, n) => names.has(n) || [...names].some(x => n.startsWith(`${x}-`)));
  const rights = useClusterRights(pool.spec.clusterName);
  const no = poolReason(pool, rights);
  const cols: Column<MachineStatus>[] = [
    {
      id: 'node',
      header: 'Node',
      sort: m => m.nodeName ?? m.name,
      cell: m => (
        <Box>
          <Mono>{m.nodeName ?? m.name}</Mono>
          {m.message && <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '60ch', whiteSpace: 'normal' }}>{plain(m.message)}</Box>}
        </Box>
      ),
    },
    { id: 'state', header: 'State', sort: m => machinePhase(m).word, cell: m => <StateLabel tone={machinePhase(m).tone}>{machinePhase(m).word}</StateLabel> },
    {
      id: 'version',
      header: 'Version',
      sort: m => m.version ?? '',
      cell: m => (
        <Box>
          {m.version ?? '—'}
          {!m.upToDate && <Box sx={{ fontSize: t.type.small, color: t.muted }}>will be replaced</Box>}
        </Box>
      ),
    },
    { id: 'address', header: 'Address', minWidth: 800, cell: m => (m.addresses?.length ? <Mono><span title={m.addresses.join(', ')}>{m.addresses[0]}</span></Mono> : '—') },
    {
      id: 'workload',
      header: 'Runs as',
      minWidth: 700,
      cell: m => {
        const w = workloadLink(m.workload);
        return w ? w.href ? <RLink to={w.href}>{w.label}</RLink> : w.label : '—';
      },
    },
    { id: 'age', header: 'Created', minWidth: 620, sort: m => m.createdAt ?? '', cell: m => <When at={m.createdAt} now={v.now} /> },
    {
      id: 'do',
      header: <Box sx={{ position: 'absolute', clip: 'rect(0 0 0 0)' }}>Actions</Box>,
      align: 'right',
      width: 96,
      cell: m => {
        const name = m.nodeName ?? m.name;
        const gone = m.phase === 'Deleting' ? 'It is being removed' : null;
        const noReplace = no ?? gone ?? machineAskRefusal(pool, 'replace');
        const noRemove = no ?? gone ?? machineAskRefusal(pool, 'remove');
        return (
          <Box sx={{ display: 'flex', justifyContent: 'flex-end' }}>
            <IconAction icon="mdi:autorenew" label={noReplace ?? `Replace the node ${name}`} disabled={!!noReplace} onClick={() => replaceNode(pool, m)} />
            <IconAction icon="mdi:minus-circle-outline" label={noRemove ?? `Remove the node ${name}: the pool gets smaller`} disabled={!!noRemove} onClick={() => removeNode(pool, m)} />
          </Box>
        );
      },
    },
  ];
  return (
    <>
      <Panel dense>
        <DataTable
          label={`Machines of ${pool.metadata.name}`}
          rows={machines}
          columns={cols}
          rowKey={m => m.name}
          initialSort={{ id: 'node', dir: 'asc' }}
          empty={
            <Empty icon="mdi:server-network" title={(pool.spec.replicas ?? 1) === 0 ? 'The pool has no nodes' : 'No machine yet'}>
              {(pool.spec.replicas ?? 1) === 0 ? 'Scale it to get some.' : plain(pool.status?.message) || 'Cloister makes them once the control plane answers.'}
            </Empty>
          }
        />
      </Panel>
      <Panel title="What happened">
        <Events lines={events.lines} error={events.error} now={v.now} />
      </Panel>
      {!!pool.status?.conditions?.length && (
        <Panel title="Conditions">
          <KV
            rows={pool.status.conditions.map(c => [
              c.type,
              <Box key={c.type}>
                <StateLabel tone={poolConditionTone(pool, c)} wrap>
                  {c.status === 'True' ? 'Yes' : c.status !== 'False' ? 'Not known' : poolConditionTone(pool, c) === 'move' ? 'Not yet' : 'No'}
                  {c.message ? `. ${plain(c.message)}` : ''}
                </StateLabel>
                <Box sx={{ fontSize: t.type.small, color: t.muted }}>
                  changed <When at={c.lastTransitionTime} now={v.now} />
                </Box>
              </Box>,
            ])}
          />
        </Panel>
      )}
    </>
  );
}

function PoolSettings({ pool }: { pool: NodePool }) {
  const t = useTokens();
  const v = useCloister();
  const s = pool.spec;
  const provider = providerOf(v, pool);
  const h = s.healthCheck;
  const age = pool.metadata.creationTimestamp ? v.now - (ms(pool.metadata.creationTimestamp) ?? v.now) : null;
  const list = (x: string[]) => (x.length ? x.map(y => <Box key={y}><Mono>{y}</Mono></Box>) : 'None');
  return (
    <Columns min={380}>
      <Panel title="Each node">
        <Box sx={{ display: 'flex', gap: 1, alignItems: 'center', mb: 1.5, flexWrap: 'wrap' }}>
          <ProviderIcon provider={provider} />
          <RLink to={providerHref(s.provider)}>{provider?.spec.displayName ?? s.provider}</RLink>
          <LevelChip level={provider?.spec.isolation?.level} />
        </Box>
        <KV
          rows={summaryRows(provider?.spec.parametersSchema, s.parameters).map(r => [
            r.label,
            <Box component="span" key={r.path} sx={{ overflowWrap: 'anywhere' }}>
              {r.words}
              {r.isDefault && <Box component="span" sx={{ color: t.muted, fontSize: t.type.small }}> (default)</Box>}
            </Box>,
          ])}
        />
      </Panel>
      <Stack>
        <Panel title="How they are kept">
          <KV
            rows={[
              ['Version', s.kubernetesVersion ? `Fixed at ${s.kubernetesVersion}` : 'Follows the control plane'],
              ['Replacing nodes', rolloutWords(s.rollout, s.replicas ?? 1)],
              [
                'Health checks',
                h?.enabled === false
                  ? 'Off: a node that stops answering stays until somebody acts'
                  : `A node silent for ${spanWords((h?.unhealthyAfterSeconds ?? 300) * 1000)}, or that does not join in ${spanWords((h?.startupTimeoutSeconds ?? 1200) * 1000)}, is replaced. Never when more than ${h?.maxUnhealthy ?? '40%'} are silent`,
              ],
              ['Age', age === null ? '—' : spanWords(age)],
            ]}
          />
        </Panel>
        <Panel title="On every node">
          <KV
            rows={[
              ['Labels', list(Object.entries(s.labels ?? {}).map(([k, x]) => `${k}=${x}`))],
              ['Taints', list((s.taints ?? []).map(x => `${x.key}${x.value ? `=${x.value}` : ''}:${x.effect}`))],
              ['SSH keys', list((s.sshAuthorizedKeys ?? []).map(k => k.split(' ').slice(2).join(' ') || `${k.slice(0, 24)}…`))],
              ['Before the join', list(s.preJoinCommands ?? [])],
              ['After the join', list(s.postJoinCommands ?? [])],
            ]}
          />
        </Panel>
      </Stack>
    </Columns>
  );
}
