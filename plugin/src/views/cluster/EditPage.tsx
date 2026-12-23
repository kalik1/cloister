/*
 * Edit a hosted cluster: the same form as "New cluster", with what cannot
 * be changed later locked. The version is changed by the upgrade, which
 * says what follows.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister, useHostedCluster } from '../../api/context';
import { cloisterAttrs, useCanState, useClusterRights } from '../../api/permissions';
import { clusterProblems } from '../../model/clusterSpec';
import { titleOf } from '../../model/names';
import { deepEqual } from '../../model/patch';
import { HostedCluster } from '../../model/types';
import { clusterHref, useNav } from '../../shell/nav';
import { previewChange } from '../../ui/ChangeDialog';
import { Action, LinkAction, Notice, Page } from '../../ui/kit';
import { ClusterForm } from '../create/ClusterForm';
import { SaveBar } from '../pools/PoolEditor';
import { editReason } from './actions';

const GUARDED = 'The control plane, the address of the API and the isolation protect the cluster that hosts this one. Only people who can create hosted clusters can change them: ask one of them.';

/** What a change of the spec does beyond saving it, for the parts where it is not plain. */
export function editEffects(a: HostedCluster, b: HostedCluster): string[] {
  const out: string[] = [];
  const cp = (c: HostedCluster) => ({ ...c.spec.controlPlane });
  if (!deepEqual(cp(a), cp(b))) out.push((b.spec.controlPlane?.replicas ?? 1) > 1 ? 'The control plane pods are replaced one by one.' : 'The control plane pod is replaced: the API server is away for a minute or two. What runs on the nodes keeps running.');
  if (!deepEqual(a.spec.etcd?.resources, b.spec.etcd?.resources)) out.push('The etcd pods are replaced one by one.');
  const s = [a.spec.etcd?.snapshots?.enabled, b.spec.etcd?.snapshots?.enabled];
  if (s[0] && !s[1]) out.push('No more etcd snapshots are taken. Those on the volume stay.');
  if (!s[0] && s[1]) out.push('etcd snapshots are taken from now on, on a volume of their own.');
  if (a.spec.isolation?.networkPolicies !== false && b.spec.isolation?.networkPolicies === false) out.push('The wall opens: its nodes reach the pods, Services and machines of this cluster.');
  else if (!deepEqual(a.spec.isolation, b.spec.isolation)) out.push('The new limits hold within a minute, also for connections its nodes open now.');
  const people = (c: HostedCluster) => [c.spec.access?.admins ?? [], c.spec.access?.viewers ?? []];
  if (!deepEqual(people(a), people(b))) out.push('Access changes at once. Kubeconfigs given out before keep working until they end.');
  const listed = [!!a.spec.access?.listInHeadlamp, !!b.spec.access?.listInHeadlamp];
  if (!listed[0] && listed[1]) out.push("Headlamp shows it in its own list of clusters within a minute. Headlamp is given no credential, and nobody's rights change.");
  if (listed[0] && !listed[1]) out.push("It leaves Headlamp's list of clusters within a minute. Nobody's rights change.");
  if (!deepEqual(a.spec.addons, b.spec.addons)) out.push('Add-ons that were turned off are removed from the hosted cluster; those turned on are installed.');
  return out;
}

export function EditPage({ c }: { c: HostedCluster }) {
  const v = useCloister();
  const nav = useNav();
  const name = c.metadata.name;
  const { pools } = useHostedCluster(name);
  const rights = useClusterRights(name);
  // The admission policy keeps these parts for those who can create hosted clusters: an administrator of one cluster reads them.
  const guarded = useCanState(cloisterAttrs('create', 'hostedclusters')) === false ? GUARDED : null;
  // What the edit started from: the preview merges or refuses what changed meanwhile.
  const [from] = React.useState(c);
  const [draft, setDraft] = React.useState<HostedCluster>(c);
  const problems = React.useMemo(
    () => clusterProblems({ cluster: draft, pools }, { config: v.config, clusters: v.clusters.items, providers: v.providers.items, existing: from }),
    [draft, pools, v.config, v.clusters.items, v.providers.items, from]
  );
  const same = deepEqual(from.spec, draft.spec) && deepEqual(from.metadata.labels, draft.metadata.labels);
  const save = () =>
    previewChange({
      title: `Change ${titleOf(from)}`,
      op: 'update',
      before: from,
      after: draft,
      action: 'Change the cluster',
      consequences: editEffects(from, draft),
      onDone: () => nav.push(clusterHref(name)),
    });
  return (
    <Page title={`Edit ${titleOf(c)}`} subtitle="What cannot be changed after a cluster exists is locked, with the reason." maxWidth={1100} actions={<LinkAction to={clusterHref(name)}>Back to the cluster</LinkAction>}>
      {from.metadata.resourceVersion !== c.metadata.resourceVersion && !deepEqual(from.spec, c.spec) && (
        <Notice tone="warn" title="Somebody changed this cluster while you were editing">
          Your changes are applied on top of theirs. Where both touched the same field, the preview says so.
        </Notice>
      )}
      <ClusterForm value={draft} onChange={setDraft} problems={problems} existing guarded={guarded} />
      <SaveBar problems={problems} reason={editReason(c, rights) ?? (same ? 'Nothing is changed yet' : null)}>
        {off => (
          <Box sx={{ display: 'flex', gap: 1 }}>
            <Action variant="contained" onClick={save} reason={off}>
              Review the change
            </Action>
            <LinkAction to={clusterHref(name)}>Leave it as it is</LinkAction>
          </Box>
        )}
      </SaveBar>
    </Page>
  );
}
