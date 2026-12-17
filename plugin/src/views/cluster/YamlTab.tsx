/* YAML: the HostedCluster as Kubernetes keeps it; its spec can be changed as text, through the same preview as everything else. */

import Box from '@mui/material/Box';
import React from 'react';
import { useClusterRights } from '../../api/permissions';
import { titleOf } from '../../model/names';
import { HostedCluster } from '../../model/types';
import { previewChange } from '../../ui/ChangeDialog';
import { YamlInput } from '../../ui/form';
import { Action, Panel } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import { YamlPanel } from '../../ui/YamlPanel';
import type { TabProps } from '.';
import { editReason } from './actions';

export function YamlTab({ c }: TabProps) {
  const t = useTokens();
  const rights = useClusterRights(c.metadata.name);
  // The object the edit started from: a change that arrives meanwhile is merged or refused by the preview, never overwritten.
  const [from, setFrom] = React.useState<HostedCluster | null>(null);
  const [spec, setSpec] = React.useState<unknown>(null);
  if (!from)
    return (
      <YamlPanel
        o={c}
        title={`HostedCluster ${c.metadata.name}`}
        actions={
          <Action
            icon="mdi:pencil-outline"
            reason={editReason(c, rights)}
            onClick={() => {
              setFrom(c);
              setSpec(c.spec);
            }}
          >
            Edit
          </Action>
        }
      />
    );
  const object = spec && typeof spec === 'object' && !Array.isArray(spec);
  const save = () =>
    previewChange({
      title: `Change ${titleOf(from)}`,
      op: 'update',
      before: from,
      after: { ...from, spec: spec as HostedCluster['spec'] },
      action: 'Change it',
      onDone: () => setFrom(null),
    });
  return (
    <Panel title="Edit the spec as YAML">
      <Box sx={{ fontSize: t.type.small, color: t.muted, mb: 1, maxWidth: '75ch' }}>Only the spec is yours to change; the rest is written by Kubernetes and Cloister. You see every difference, and the API server checks it, before anything is saved.</Box>
      <YamlInput value={from.spec} onChange={setSpec} label="Spec of the cluster" rows={28} />
      <Box sx={{ display: 'flex', gap: 1, mt: 1.5 }}>
        <Action variant="contained" onClick={save} reason={object ? null : 'The spec must be a list of fields'}>
          Review the change
        </Action>
        <Action onClick={() => setFrom(null)}>Leave it as it is</Action>
      </Box>
    </Panel>
  );
}
