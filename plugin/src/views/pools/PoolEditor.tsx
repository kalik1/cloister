/* A new pool of a cluster that exists, and the edit of one. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister, useHostedCluster } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { count } from '../../model/format';
import { hostShortage } from '../../model/hosts';
import { titleOf } from '../../model/names';
import { blocking, changeEffect, effectLines, FieldProblem, freeName, newPool, poolProblems, problemOf, rolloutWords } from '../../model/poolSpec';
import { NodePool, NodeProvider } from '../../model/types';
import { Loading } from '../../shell/Gate';
import { hrefFor, poolHref, useNav } from '../../shell/nav';
import { previewChange } from '../../ui/ChangeDialog';
import { Field, Step, TextInput } from '../../ui/form';
import { Action, Empty, LinkAction, Notice, Page, Panel } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import { POOL_REASON, poolReason, poolTarget, previewPool, providerOf } from './actions';
import { Pick, ProblemNotice } from './controls';
import { FormOrYaml } from './FormOrYaml';
import { PoolForm } from './PoolForm';
import { firstUsable, ProviderCards } from './providers';

/** The save button stays in sight, with the first thing that stops it. */
export function SaveBar({ problems, reason, children }: { problems: FieldProblem[]; reason?: string | null; children: (off: string | null) => React.ReactNode }) {
  const t = useTokens();
  const first = blocking(problems)[0]?.text;
  return (
    <Box sx={{ position: 'sticky', bottom: 0, zIndex: 2, background: theme => theme.palette.background.default, borderTop: `1px solid ${t.rule}`, py: 1.5, display: 'flex', gap: 1, alignItems: 'center', flexWrap: 'wrap' }}>
      {children(reason ?? first ?? null)}
      <Box role="status" sx={{ fontSize: t.type.small, color: t.muted, flex: 1, minWidth: 200 }}>
        {reason ?? (first ? `To fix first: ${first}` : '')}
      </Box>
    </Box>
  );
}

export function NewPool() {
  const v = useCloister();
  const nav = useNav();
  const asked = nav.query.get('cluster') || undefined;
  const [name, setName] = React.useState<string | undefined>(asked ?? (v.clusters.items.length === 1 ? v.clusters.items[0].metadata.name : undefined));
  const { cluster, pools, loading } = useHostedCluster(name);
  const rights = useClusterRights(name ?? '');
  const wanted = nav.query.get('provider');
  const [pool, setPool] = React.useState<NodePool | null>(null);
  const taken = pools.map(p => p.metadata.name);
  const start = (p: NodeProvider, keep?: NodePool | null): NodePool => {
    const fresh = newPool({ cluster: name!, provider: p.metadata.name, name: keep?.metadata.name ?? freeName('workers', taken), replicas: keep?.spec.replicas ?? 1, sshAuthorizedKeys: v.config?.spec?.defaults?.sshAuthorizedKeys });
    return keep ? { ...fresh, spec: { ...fresh.spec, autoscaling: keep.spec.autoscaling, labels: keep.spec.labels, taints: keep.spec.taints } } : fresh;
  };
  // The first draft waits for the lists: the cluster says which provider fits.
  const ready = !!cluster && v.providers.loaded && v.pools.loaded;
  React.useEffect(() => {
    if (!ready || pool?.spec.clusterName === name) return;
    const first = v.providers.items.find(p => p.metadata.name === wanted) ?? firstUsable(v.providers.items, cluster);
    if (first) setPool(start(first));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready, name]);
  const provider = pool ? providerOf(v, pool) : undefined;
  const problems = React.useMemo(() => (pool ? poolProblems(pool, { cluster, provider, taken }) : []), [pool, cluster, provider, taken.join()]);
  if (loading || !v.providers.loaded) return <Loading label="Reading the clusters…" />;
  const short = pool && provider?.spec.driver === 'metal' ? hostShortage(v.hosts.items, pool, provider) : null;
  const create = () =>
    pool &&
    previewChange({
      title: `Create the pool ${pool.metadata.name} in ${titleOf(cluster!)}`,
      op: 'create',
      after: pool,
      action: 'Create pool',
      consequences: [
        `${count(pool.spec.replicas ?? 1, 'node joins', 'nodes join')} ${titleOf(cluster!)}, from ${provider?.spec.displayName ?? pool.spec.provider}.`,
        ...(pool.spec.autoscaling ? [`The autoscaler keeps it between ${pool.spec.autoscaling.min} and ${pool.spec.autoscaling.max} nodes.`] : []),
        ...(short ? [short] : []),
      ],
      until: { type: 'phase', ...poolTarget(pool), done: ['Ready'], failed: ['Blocked'], warn: ['Degraded'] },
      onDone: () => nav.push(poolHref(name!, pool.metadata.name)),
    });
  return (
    <Page title="New node pool" subtitle="More nodes for a cluster, or nodes of another kind next to those it has." maxWidth={1100}>
      <Panel>
        <Field id="pool-cluster" label="Cluster" field="spec.clusterName">
          <Pick id="pool-cluster" label="Cluster" value={name} onChange={setName} empty="Choose a cluster" options={v.clusters.items.map(c => ({ value: c.metadata.name, label: c.spec.displayName ? `${titleOf(c)} (${c.metadata.name})` : c.metadata.name, disabled: !!c.metadata.deletionTimestamp }))} />
        </Field>
        {asked && !cluster && <Notice tone="warn">There is no cluster named {asked} here, or your role cannot see it.</Notice>}
      </Panel>
      {pool && cluster && (
        <>
          <Panel>
            <Step n={1} title="Where the nodes run">
              <ProviderCards name="pool-provider" value={pool.spec.provider} cluster={cluster} onChange={p => setPool(start(p, pool))} />
              {problemOf(problems, 'provider') && (
                <Notice tone="warn" sx={{ mt: 1.5 }} title="This cluster does not take such nodes">
                  {problemOf(problems, 'provider')} An administrator of the cluster can allow them under its isolation settings. Whoever breaks out of such a node reaches this cluster's machines.
                </Notice>
              )}
            </Step>
          </Panel>
          <Panel>
            <Step n={2} title="Its nodes">
              <FormOrYaml spec={pool.spec} onSpec={spec => setPool({ ...pool, spec: { ...spec, clusterName: name! } })} label="The pool's spec as YAML">
                <Field id="pool-name" label="Name" field="metadata.name" problem={problemOf(problems, 'metadata.name')} help="The nodes carry it in their names. It cannot be changed later.">
                  <TextInput id="pool-name" value={pool.metadata.name} onChange={x => setPool({ ...pool, metadata: { ...pool.metadata, name: (x ?? '').trim() } })} mono />
                </Field>
                <PoolForm pool={pool} onChange={setPool} provider={provider} cluster={cluster} problems={problems} brief />
              </FormOrYaml>
            </Step>
          </Panel>
          {short && <Notice tone="warn">{short}</Notice>}
          <ProblemNotice problems={problems} />
          <SaveBar problems={problems} reason={rights.pools === false ? POOL_REASON : null}>
            {off => (
              <>
                <Action variant="contained" reason={off} onClick={create}>
                  Review and create
                </Action>
                <LinkAction to={hrefFor('pools')} variant="text">
                  Cancel
                </LinkAction>
              </>
            )}
          </SaveBar>
        </>
      )}
      {cluster && !pool && v.providers.loaded && (
        <Empty icon="mdi:server-network-off" title="No place to run nodes" action={<LinkAction to={hrefFor('providers')}>Providers</LinkAction>}>
          Every provider is off or misses something. Turn one on first.
        </Empty>
      )}
    </Page>
  );
}

export function EditPool({ pool }: { pool: NodePool }) {
  const v = useCloister();
  const nav = useNav();
  const { cluster } = useHostedCluster(pool.spec.clusterName);
  const rights = useClusterRights(pool.spec.clusterName);
  const provider = providerOf(v, pool);
  const [draft, setDraft] = React.useState(pool);
  // What it was when the form opened: the edit is applied on top of the live object (ChangeDialog), not over it.
  const [base] = React.useState(pool);
  const problems = React.useMemo(() => poolProblems(draft, { cluster, provider, existing: true }), [draft, cluster, provider]);
  const effect = changeEffect(base.spec, draft.spec);
  const same = JSON.stringify(base.spec) === JSON.stringify(draft.spec);
  const moved = (pool.metadata.generation ?? 0) !== (base.metadata.generation ?? 0);
  const back = poolHref(pool.spec.clusterName, pool.metadata.name);
  return (
    <>
      <Panel>
        <FormOrYaml spec={draft.spec} onSpec={spec => setDraft({ ...draft, spec: { ...spec, clusterName: base.spec.clusterName, provider: base.spec.provider } })} label="The pool's spec as YAML">
          <PoolForm pool={draft} onChange={setDraft} provider={provider} cluster={cluster} problems={problems} />
        </FormOrYaml>
      </Panel>
      {moved && <Notice tone="warn" title="The pool changed while you were editing">The preview shows your changes on top of what it is now.</Notice>}
      {effect.replaces && (
        <Notice tone="warn" title="Every node will be replaced">
          Because {effect.because.join(' and ')} changed. {rolloutWords(draft.spec.rollout, draft.spec.replicas ?? 1)}
        </Notice>
      )}
      <ProblemNotice problems={problems} />
      <SaveBar problems={problems} reason={poolReason(pool, rights) ?? (same ? 'Nothing changed yet.' : null)}>
        {off => (
          <>
            <Action variant="contained" reason={off} onClick={() => previewPool(base, draft, { title: `Change the pool ${pool.metadata.name}`, action: 'Apply', lines: effectLines(base, draft), onDone: () => nav.push(back) })}>
              Review the change
            </Action>
            <LinkAction to={back} variant="text">
              Cancel
            </LinkAction>
          </>
        )}
      </SaveBar>
    </>
  );
}
