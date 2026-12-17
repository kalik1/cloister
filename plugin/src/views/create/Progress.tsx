/*
 * A cluster on its way: each step as the operator reports it, what is slow
 * or wrong with where to look, and at the end what to do with it. It is a
 * page with an address: it can be left and opened again.
 */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import CircularProgress from '@mui/material/CircularProgress';
import React from 'react';
import { useCloister, useHostedCluster } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { Creation, creationOf, CreationStep } from '../../model/clusterSpecSteps';
import { count, ms, spanWords } from '../../model/format';
import { cpNamespace, titleOf } from '../../model/names';
import { ListProblem, Loading, useGatewayReason } from '../../shell/Gate';
import { clusterHref, hrefFor, newPoolHref } from '../../shell/nav';
import { CopyButton } from '../../ui/Copy';
import { Action, Band, Empty, LinkAction, Mono, Notice, Page, Panel } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { bandButton, bandPrimaryButton, STATE } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';
import { kubeconfigReason, openKubeconfig } from '../cluster/kubeconfig';
import { Events } from '../pools/Events';
import { useEvents } from '../pools/useEvents';

const WORD = { done: 'Done', running: 'Working on it', waiting: 'Waits', problem: 'Needs a look' } as const;

function StepMark({ state }: { state: CreationStep['state'] }) {
  const t = useTokens();
  if (state === 'running') return <CircularProgress size={18} thickness={5} aria-hidden />;
  const [icon, color] = state === 'done' ? ['mdi:check-circle', STATE.ok] : state === 'problem' ? ['mdi:alert-circle', STATE.err] : ['mdi:circle-outline', t.muted];
  return <Icon icon={icon} width={20} style={{ color }} aria-hidden />;
}

export function Steps({ creation, since }: { creation: Creation; since: number | null }) {
  const t = useTokens();
  return (
    <Box component="ol" aria-label="Steps" sx={{ listStyle: 'none', m: 0, p: 0 }}>
      {creation.steps.map((s, i) => (
        <Box component="li" key={s.id} aria-current={s.state === 'running' ? 'step' : undefined} sx={{ display: 'grid', gridTemplateColumns: '24px minmax(0, 1fr) auto', gap: 1.5, py: 1.25, borderTop: i ? `1px solid ${t.rule}` : 'none', opacity: s.state === 'waiting' ? 0.7 : 1 }}>
          <Box sx={{ pt: 0.25, display: 'flex', justifyContent: 'center' }}>
            <StepMark state={s.state} />
          </Box>
          <Box sx={{ minWidth: 0 }}>
            <Box sx={{ fontWeight: 600 }}>{s.title}</Box>
            <Box sx={{ color: t.muted, fontSize: t.type.small }}>{s.text}</Box>
            {s.message && <Box sx={{ fontSize: t.type.small, mt: 0.25, overflowWrap: 'anywhere', color: s.state === 'problem' ? 'error.main' : t.text }}>{s.message}</Box>}
          </Box>
          <Box sx={{ fontSize: t.type.small, color: t.muted, whiteSpace: 'nowrap' }}>{s.state === 'done' && s.at && since ? `after ${spanWords(Math.max(1000, s.at - since))}` : WORD[s.state]}</Box>
        </Box>
      ))}
    </Box>
  );
}

export function ProgressPage({ name }: { name: string }) {
  const t = useTokens();
  const v = useCloister();
  const { cluster, pools, loading } = useHostedCluster(name);
  const rights = useClusterRights(name);
  const gateway = useGatewayReason();
  const events = useEvents(cluster ? cpNamespace(name) : undefined, () => true);
  if (loading) return <Loading label="Looking for the cluster…" />;
  if (!cluster)
    return (
      <Page title={name}>
        <ListProblem list={v.clusters} what="the hosted clusters" />
        {!v.clusters.error && (
          <Empty icon="mdi:cube-off-outline" title={`There is no cluster named ${name}`} action={<LinkAction to={hrefFor('create')}>New cluster</LinkAction>}>
            If you just created it, it shows here in a few seconds.
          </Empty>
        )}
      </Page>
    );
  const c = creationOf(cluster, pools, v.now);
  const since = ms(cluster.metadata.creationTimestamp);
  const took = since ? spanWords(Math.max(1000, v.now - since)) : '';
  const stuck = cluster.status?.phase === 'Failed' || c.steps.some(s => s.state === 'problem');
  const noConfig = kubeconfigReason(cluster, gateway) ?? (c.usable ? null : 'Its API server does not answer yet') ?? (rights.viewerKubeconfig === false && rights.adminKubeconfig === false ? 'Your role cannot get a kubeconfig of this cluster' : null);
  const warnings = events.lines?.filter(e => e.warning) ?? [];
  return (
    <Page title={c.ready ? `${titleOf(cluster)} is ready` : `Creating ${titleOf(cluster)}`} subtitle={c.ready ? undefined : 'You can leave this page: the work goes on, and the cluster page brings you back here.'} maxWidth={1100}>
      <Band label="Progress">
        <Box sx={{ display: 'flex', gap: 3, flexWrap: 'wrap', alignItems: 'center' }}>
          <Box sx={{ flex: '1 1 320px', minWidth: 0 }}>
            <Box role="status" sx={{ fontSize: t.type.title, fontWeight: 600 }}>
              {c.ready ? 'Everything is in place' : `${c.done} of ${count(c.steps.length, 'step')} done`}
            </Box>
            <Box sx={{ color: t.bandMuted }}>{c.ready ? `Kubernetes ${cluster.status?.version ?? cluster.spec.kubernetesVersion}, with ${count(cluster.status?.nodes?.ready ?? 0, 'node')}.` : `Started ${took} ago. ${cluster.status?.message ?? 'Waiting for the operator.'}`}</Box>
            <Box role="progressbar" aria-label="Creation" aria-valuemin={0} aria-valuemax={c.steps.length} aria-valuenow={c.done} sx={{ mt: 1.5, height: 6, borderRadius: '2px', background: `${t.bandText}26`, overflow: 'hidden' }}>
              <Box sx={{ width: `${(c.done / c.steps.length) * 100}%`, height: '100%', background: stuck ? STATE.warn : t.bandText, transition: 'width .4s', '@media (prefers-reduced-motion: reduce)': { transition: 'none' } }} />
            </Box>
            {c.usable && cluster.status?.endpoint && (
              <Box sx={{ mt: 1.25, display: 'flex', alignItems: 'center', gap: 0.5, fontSize: t.type.small }}>
                <Mono>{cluster.status.endpoint}</Mono>
                <CopyButton text={cluster.status.endpoint} what="The address of the API" color={t.bandText} />
              </Box>
            )}
          </Box>
          <Box sx={{ display: 'flex', gap: 1, flexWrap: 'wrap' }}>
            <Action icon="mdi:download-outline" reason={noConfig} onClick={() => openKubeconfig(cluster)} sx={c.usable ? bandPrimaryButton(t) : bandButton(t)}>
              Download kubeconfig
            </Action>
            <LinkAction to={clusterHref(name)} sx={bandButton(t)}>
              Open the cluster
            </LinkAction>
          </Box>
        </Box>
      </Band>
      {cluster.spec.paused && <Notice title="The cluster is paused">Cloister builds nothing until you resume it, on the cluster page.</Notice>}
      {c.quietMinutes !== null && (
        <Notice tone="warn" title={`Nothing has moved for ${count(c.quietMinutes, 'minute')}`}>
          The first cluster downloads its images, which can take a while. If the step below shows no reason, look at the warnings under it.
        </Notice>
      )}
      {v.pools.loaded && !pools.length && (
        <Notice tone="warn" title="It has no pool of nodes" action={<LinkAction to={newPoolHref(name)}>Add a pool</LinkAction>}>
          The control plane runs, but workloads have nowhere to go.
        </Notice>
      )}
      <Panel title={c.ready ? `It took ${creationTook(c, since)}` : 'Steps'} actions={stuck ? <StateLabel tone="err">Needs a look</StateLabel> : undefined}>
        <Steps creation={c} since={since} />
      </Panel>
      {(warnings.length > 0 || (!c.ready && events.error)) && !c.ready && (
        <Panel title="What Kubernetes warns about">
          <Events lines={events.lines && warnings} error={events.error} now={v.now} />
        </Panel>
      )}
    </Page>
  );
}

/** From the creation to the last step with a time. */
function creationTook(c: Creation, since: number | null): string {
  const last = Math.max(0, ...c.steps.map(s => s.at ?? 0));
  return since && last > since ? spanWords(last - since) : 'a moment';
}
