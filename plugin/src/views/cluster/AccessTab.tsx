/* Access: get a kubeconfig, use it with kubectl, who has access, join a machine by hand, list it in Headlamp. */

import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import React from 'react';
import { useCloister } from '../../api/context';
import { useHeadlampClusters } from '../../api/headlampClusters';
import { useClusterRights } from '../../api/permissions';
import { AccessRow, accessRows, Level, LEVEL_TITLES, SUBJECT_WORDS, subjectProblem, tidySubject, withAccess } from '../../model/access';
import { headlampBlock, headlampEntry } from '../../model/headlamp';
import { titleOf } from '../../model/names';
import { HostedCluster, Subject } from '../../model/types';
import { GatewayNotice, useGatewayReason } from '../../shell/Gate';
import { headlampClusterUrl, useNav } from '../../shell/nav';
import { previewChange } from '../../ui/ChangeDialog';
import { CodeBlock } from '../../ui/Copy';
import { DataTable } from '../../ui/DataTable';
import { SelectInput } from '../../ui/form';
import { Action, Columns, Empty, Mono, Notice, Panel } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import type { TabProps } from '.';
import { editReason, setHeadlamp } from './actions';
import { openJoin } from './joinToken';
import { kubeconfigFile, kubeconfigReason, openKubeconfig } from './kubeconfig';

const who = (s: Subject) => `${SUBJECT_WORDS[s.kind].toLowerCase()} ${s.kind === 'ServiceAccount' && s.namespace ? `${s.namespace}/` : ''}${s.name}`;

function changeAccess(c: HostedCluster, s: Subject, level: Level | null, was?: Level) {
  return previewChange({
    title: level ? `Give ${who(s)} access to ${titleOf(c)}` : `Take the access to ${titleOf(c)} from ${who(s)}`,
    op: 'update',
    before: c,
    after: withAccess(c, s, level),
    action: level ? 'Give access' : 'Take access away',
    danger: !level,
    consequences: level
      ? [
          level === 'admins'
            ? 'They change and delete its pools, change its settings, get administrator kubeconfigs and join commands. Inside the hosted cluster they can do everything, Secrets included.'
            : 'They see this cluster here, look at what runs in it, and get kubeconfigs that only read. No Secrets.',
          'They get nothing else on this cluster.',
          ...(was && was !== level ? [`It replaces what they had: ${LEVEL_TITLES[was].toLowerCase()}.`] : []),
        ]
      : ['They no longer see it here, and cannot get new kubeconfigs.', 'Kubeconfigs they have keep working until they end. They cannot be taken back one by one.'],
  });
}

function AddForm({ c, have, off }: { c: HostedCluster; have: AccessRow[]; off: string | null }) {
  const [kind, setKind] = React.useState<Subject['kind']>('User');
  const [name, setName] = React.useState('');
  const [namespace, setNamespace] = React.useState('');
  const [level, setLevel] = React.useState<Level>('viewers');
  const s: Subject = { kind, name, namespace };
  const sameLevel = have.filter(r => r.level === level);
  const problem = subjectProblem(s, sameLevel);
  const before = have.find(r => r.level !== level && subjectProblem(s, [r]) === 'It is in the list already.');
  return (
    <Box
      component="form"
      aria-label="Give somebody access"
      onSubmit={async (e: React.FormEvent) => {
        e.preventDefault();
        if (problem || off) return;
        if (await changeAccess(c, tidySubject(s), level, before?.level)) setName('');
      }}
      sx={{ display: 'flex', gap: 1, flexWrap: 'wrap', alignItems: 'flex-start', px: 2, py: 1.5 }}
    >
      <SelectInput id="access-kind" value={kind} onChange={x => x && setKind(x as Subject['kind'])} options={(Object.keys(SUBJECT_WORDS) as Subject['kind'][]).map(k => ({ value: k, label: SUBJECT_WORDS[k] }))} />
      {kind === 'ServiceAccount' && <TextField size="small" label="Its namespace" value={namespace} onChange={e => setNamespace(e.target.value)} inputProps={{ spellCheck: false }} />}
      <TextField size="small" label={`${SUBJECT_WORDS[kind]} name`} value={name} onChange={e => setName(e.target.value)} helperText={name && problem ? problem : undefined} error={!!name && !!problem} inputProps={{ spellCheck: false }} sx={{ minWidth: 220 }} />
      <SelectInput id="access-level" value={level} onChange={x => x && setLevel(x as Level)} options={(['viewers', 'admins'] as const).map(l => ({ value: l, label: LEVEL_TITLES[l] }))} />
      <Action type="submit" variant="contained" reason={off ?? (name ? problem : 'Type a name first')} sx={{ mt: 0.4 }}>
        Give access
      </Action>
    </Box>
  );
}

/** The cluster in Headlamp's own list of clusters: whether it is there, and the switch. */
function HeadlampPanel({ c, off }: { c: HostedCluster; off: string | null }) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const name = c.metadata.name;
  const entry = headlampEntry(c, v.config, useHeadlampClusters());
  const asked = entry.state !== 'off';
  return (
    <Panel
      title="In Headlamp"
      actions={
        asked ? (
          <Action onClick={() => setHeadlamp(c, false)} reason={off}>
            Take it off the list
          </Action>
        ) : (
          <Action icon="mdi:playlist-plus" onClick={() => setHeadlamp(c, true)} reason={off ?? headlampBlock(name, v.config)}>
            List it in Headlamp
          </Action>
        )
      }
    >
      <Box sx={{ fontSize: t.type.body, maxWidth: '65ch', '& p': { mt: 0, mb: 1 } }}>
        {entry.state === 'off' && (
          <>
            <p>Headlamp can have this cluster in its own list of clusters, next to this one, with every page it has: workloads, storage, logs, a terminal in a pod.</p>
            <p style={{ marginBottom: 0 }}>It is given no credential. It reaches the cluster through Cloister's gateway, and each person signs in to it with their token of this cluster and does in it what their role here allows.</p>
          </>
        )}
        {entry.state === 'listed' && (
          <>
            <p>
              Headlamp lists it as <Mono>{name}</Mono>.
            </p>
            <Box sx={{ mb: 1 }}>
              <Action icon="mdi:open-in-app" variant="contained" onClick={() => nav.push(headlampClusterUrl(name))}>
                Open it in Headlamp
              </Action>
            </Box>
            <Box sx={{ fontSize: t.type.small, color: t.muted }}>
              The first time, Headlamp asks you to sign in to it: give the token you use for this cluster. Until then Headlamp's list of clusters says "Insufficient permissions" beside it.
            </Box>
          </>
        )}
        {entry.state === 'waiting' && (
          <Notice tone="move" title="On its way into Headlamp's list">
            {entry.where}
          </Notice>
        )}
        {entry.state === 'blocked' && (
          <Notice tone="warn" title="It is not in Headlamp's list">
            {entry.reason}
          </Notice>
        )}
      </Box>
    </Panel>
  );
}

export function AccessTab({ c }: TabProps) {
  const t = useTokens();
  const v = useCloister();
  const name = c.metadata.name;
  const rights = useClusterRights(name);
  const gateway = useGatewayReason();
  const rows = accessRows(c);
  const off = editReason(c, rights);
  const noConfig = kubeconfigReason(c, gateway);
  const file = kubeconfigFile(name, 'admin');
  const joinOff = kubeconfigReason(c, gateway) ?? (rights.joinToken === false ? 'Your role cannot make join commands for this cluster' : null);
  return (
    <>
      <GatewayNotice what="kubeconfigs and join commands" />
      <Columns min={400}>
        <Panel title="Use it with kubectl">
          <Box component="ol" sx={{ m: 0, pl: 2.5, fontSize: t.type.body, '& > li': { mb: 1.5 } }}>
            <li>
              Get a kubeconfig, for as long as you need it.
              <Box sx={{ mt: 0.75, display: 'flex', gap: 1, flexWrap: 'wrap' }}>
                <Action icon="mdi:eye-outline" onClick={() => openKubeconfig(c, 'viewer')} reason={noConfig ?? (rights.viewerKubeconfig === false ? 'Your role does not give read-only kubeconfigs of this cluster' : null)}>
                  To look only
                </Action>
                <Action icon="mdi:key-variant" variant="contained" onClick={() => openKubeconfig(c, 'admin')} reason={noConfig ?? (rights.adminKubeconfig === false ? 'Your role does not give administrator kubeconfigs of this cluster' : null)}>
                  As administrator
                </Action>
              </Box>
            </li>
            <li>
              Use it in this shell:
              <Box sx={{ mt: 0.75 }}>
                <CodeBlock label="the commands for this shell" text={`export KUBECONFIG=$PWD/${file}\nkubectl get nodes`} />
              </Box>
            </li>
            <li>
              Or add it to the clusters you have, then switch by name:
              <Box sx={{ mt: 0.75 }}>
                <CodeBlock label="the commands that add it for good" text={`cp ~/.kube/config ~/.kube/config.before-${name}\n(umask 077; KUBECONFIG=~/.kube/config:$PWD/${file} kubectl config view --flatten > ~/.kube/config.new) && mv ~/.kube/config.new ~/.kube/config\nkubectl config get-contexts`} />
              </Box>
            </li>
          </Box>
          {c.spec.controlPlane?.oidc && (
            <Box sx={{ fontSize: t.type.small, color: t.muted }}>
              This cluster also takes the people of <Mono>{c.spec.controlPlane.oidc.issuerURL}</Mono>. What they may do there is written in RBAC inside the hosted cluster.
            </Box>
          )}
        </Panel>
        <Panel
          title="Join a machine by hand"
          actions={
            <Action icon="mdi:console" onClick={() => openJoin(c)} reason={joinOff}>
              Make a join command
            </Action>
          }
        >
          <Box sx={{ fontSize: t.type.body, maxWidth: '65ch' }}>
            <p style={{ marginTop: 0 }}>Node pools make, repair and upgrade nodes for you. For a machine no pool can make, Cloister gives you a command that joins it, and a script that also installs what is missing.</p>
            <p style={{ marginBottom: 0 }}>You look after such a node yourself.</p>
          </Box>
        </Panel>
        <HeadlampPanel c={c} off={off} />
      </Columns>
      <Panel title="Who has access" dense>
        <Box sx={{ px: 2, py: 1, fontSize: t.type.small, color: t.muted, borderBottom: `1px solid ${t.rule}` }}>
          People of this cluster who may use this one hosted cluster. Those with the roles cloister-viewer, cloister-operator and cloister-admin reach every hosted cluster and are not listed here.
        </Box>
        <DataTable
          label="Who has access"
          rows={rows}
          rowKey={r => `${r.level}/${who(r.subject)}`}
          columns={[
            { id: 'who', header: 'Who', sort: r => r.subject.name, cell: r => <Mono>{r.subject.kind === 'ServiceAccount' && r.subject.namespace ? `${r.subject.namespace}/` : ''}{r.subject.name}</Mono> },
            { id: 'kind', header: 'Kind', sort: r => r.subject.kind, cell: r => SUBJECT_WORDS[r.subject.kind] },
            { id: 'level', header: 'May do', sort: r => r.level, cell: r => LEVEL_TITLES[r.level] },
            {
              id: 'off',
              header: '',
              align: 'right',
              cell: r => (
                <Action onClick={() => changeAccess(c, r.subject, null)} reason={off} aria-label={`Take access from ${r.subject.name}`}>
                  Take away
                </Action>
              ),
            },
          ]}
          empty={
            <Empty icon="mdi:account-outline" title="Nobody in particular">
              {v.permissions.manageClusters === false ? 'You see it because someone gave you a role for every hosted cluster.' : 'Only people with a Cloister role reach it. Below you give one person, group or service account access to this cluster alone.'}
            </Empty>
          }
        />
        <Box sx={{ borderTop: `1px solid ${t.rule}` }}>
          <AddForm c={c} have={rows} off={off} />
        </Box>
      </Panel>
    </>
  );
}
