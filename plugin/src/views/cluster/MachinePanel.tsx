/* One node: its life in steps, what it is here, and the live node as the hosted cluster sees it. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { useHostedList } from '../../api/gateway';
import { useClusterRights } from '../../api/permissions';
import { cores } from '../../model/capacity';
import { bytes } from '../../model/format';
import { LifeStep, lifeSteps, liveNode, machineWord } from '../../model/machines';
import { Tone } from '../../model/phase';
import { plain } from '../../model/plain';
import { machineAskRefusal } from '../../model/poolSpec';
import { HostedCluster, MachineStatus, NodePool, Obj } from '../../model/types';
import { podState, usesOf } from '../../model/workloads';
import { GatewayNotice, useGatewayReason } from '../../shell/Gate';
import { clusterHref, poolHref, workloadLink } from '../../shell/nav';
import { Action, Columns, KV, LinkAction, Mono, Panel, RLink, When } from '../../ui/kit';
import { Glyph, StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { poolReason, removeNode, replaceNode } from '../pools/actions';

const STEP_TONE: Record<LifeStep['state'], Tone> = { done: 'ok', now: 'move', todo: 'idle', failed: 'err' };
const STEP_WORD: Record<LifeStep['state'], string> = { done: 'Done', now: 'Now', todo: 'Not yet', failed: 'Stuck here' };

function Life({ m }: { m: MachineStatus }) {
  const t = useTokens();
  const v = useCloister();
  return (
    <Box component="ol" aria-label="Life of the node" sx={{ listStyle: 'none', m: 0, p: 0 }}>
      {lifeSteps(m).map((s, i, all) => (
        <Box component="li" key={s.id} aria-current={s.state === 'now' ? 'step' : undefined} sx={{ display: 'grid', gridTemplateColumns: '14px minmax(0, 1fr)', columnGap: 1.25, pb: 1.25, position: 'relative' }}>
          <Box sx={{ pt: 0.5, position: 'relative' }}>
            <Glyph tone={STEP_TONE[s.state]} size={10} title={STEP_WORD[s.state]} />
            {i < all.length - 1 && <Box aria-hidden sx={{ position: 'absolute', left: 4.5, top: 20, bottom: -10, width: '1px', background: t.rule }} />}
          </Box>
          <Box>
            <Box sx={{ fontSize: t.type.body, fontWeight: 600, color: s.state === 'todo' ? t.muted : undefined }}>
              {s.title}
              {s.id === 'asked' && (
                <Box component="span" sx={{ ml: 1, fontWeight: 400, color: t.muted, fontSize: t.type.small }}>
                  <When at={m.createdAt} now={v.now} />
                </Box>
              )}
            </Box>
            <Box sx={{ fontSize: t.type.small, color: t.muted, overflowWrap: 'anywhere' }}>{s.text}</Box>
          </Box>
        </Box>
      ))}
    </Box>
  );
}

function Live({ c, node }: { c: HostedCluster; node: Obj | undefined }) {
  const t = useTokens();
  const name = c.metadata.name;
  const node0 = node?.metadata.name;
  const pods = useHostedList(name, node0 ? '/api/v1/pods' : null, 20_000, { fieldSelector: `spec.nodeName=${node0}` });
  const metrics = useHostedList(name, node0 && c.spec.addons?.metricsServer !== false ? '/apis/metrics.k8s.io/v1beta1/nodes' : null, 30_000);
  if (!node) return <Box sx={{ fontSize: t.type.body, color: t.muted }}>The hosted cluster does not know this node yet.</Box>;
  const l = liveNode(node);
  const raw: any = metrics.items.find(m => m.metadata.name === node0);
  const use = raw ? usesOf([{ ...raw, metadata: { ...raw.metadata, namespace: '' }, containers: [{ usage: raw.usage }] }]).get(`/${node0}`) : undefined;
  const bad = pods.items.filter(p => ['err', 'warn'].includes(podState(p).tone)).length;
  return (
    <KV
      labelWidth={130}
      rows={[
        ['State', <StateLabel tone={!l.ready || l.troubles.length ? 'warn' : 'ok'}>{[l.ready ? 'Ready' : 'Not ready', ...l.troubles, ...(l.unschedulable ? ['takes no new pods'] : [])].join(', ')}</StateLabel>],
        ['Pods', pods.loaded && !pods.error ? <RLink to={clusterHref(name, 'workloads', 'pods', { q: node0 })}>{`${pods.items.length} of ${l.pods}${bad ? `, ${bad} not well` : ''}`}</RLink> : '—'],
        ['CPUs', use ? `${cores(use.cpu)} used of ${cores(l.cpu)}` : cores(l.cpu)],
        ['Memory', use ? `${bytes(use.memory)} used of ${bytes(l.memory)}` : bytes(l.memory)],
        ['kubelet', l.version],
        ['System', l.os],
        ['Runtime', l.runtime],
        ['Addresses', l.addresses.length ? l.addresses.map(a => <Box key={a}><Mono>{a}</Mono></Box>) : '—'],
      ]}
    />
  );
}

export function MachinePanel({ c, pool, m, node }: { c: HostedCluster; pool: NodePool; m: MachineStatus; node?: Obj }) {
  const t = useTokens();
  const v = useCloister();
  const rights = useClusterRights(c.metadata.name);
  const gateway = useGatewayReason();
  const w = workloadLink(m.workload);
  const ph = machineWord(m, node);
  const provider = v.providers.items.find(p => p.metadata.name === pool.spec.provider);
  return (
    <Panel
      title={`Node ${m.nodeName || m.name}`}
      actions={
        <Box sx={{ display: 'flex', gap: 1, alignItems: 'center', flexWrap: 'wrap', py: 0.5 }}>
          <StateLabel tone={ph.tone}>{ph.word}</StateLabel>
          {w?.href && <LinkAction to={w.href}>{w.label}</LinkAction>}
          <Action icon="mdi:autorenew" onClick={() => replaceNode(pool, m)} reason={poolReason(pool, rights) ?? machineAskRefusal(pool, 'replace')}>
            Replace it
          </Action>
          <Action icon="mdi:minus-circle-outline" onClick={() => removeNode(pool, m)} reason={poolReason(pool, rights) ?? machineAskRefusal(pool, 'remove')}>
            Remove it
          </Action>
          <LinkAction to={clusterHref(c.metadata.name, 'nodes')}>Close</LinkAction>
        </Box>
      }
    >
      <Columns min={260} gap={3}>
        <Box>
          <Box component="h3" sx={{ fontSize: t.type.body, fontWeight: 600, mt: 0, mb: 1 }}>
            From birth to death
          </Box>
          <Life m={m} />
        </Box>
        <Box>
          <Box component="h3" sx={{ fontSize: t.type.body, fontWeight: 600, mt: 0, mb: 1 }}>
            Here
          </Box>
          <KV
            labelWidth={110}
            rows={[
              ['Pool', <RLink to={poolHref(c.metadata.name, pool.metadata.name)}>{pool.metadata.name}</RLink>],
              ['Made by', provider?.spec.displayName ?? pool.spec.provider],
              ['Runs as', w ? <Mono>{`${w.namespace}/${w.name}`}</Mono> : 'Nothing yet'],
              ['Version', m.version || '—'],
              ['Settings', m.upToDate ? 'As the pool asks' : 'Older than the pool asks: it will be replaced'],
              m.message ? ['Says', plain(m.message)] : null,
            ]}
          />
        </Box>
        <Box>
          <Box component="h3" sx={{ fontSize: t.type.body, fontWeight: 600, mt: 0, mb: 1 }}>
            In the hosted cluster
          </Box>
          {gateway ? <GatewayNotice what="the live node" /> : <Live c={c} node={node} />}
        </Box>
      </Columns>
    </Panel>
  );
}
