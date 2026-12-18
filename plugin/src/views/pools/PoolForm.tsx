/*
 * Every field of a NodePool (operator/api NodePoolSpec), in the order
 * people think of it: how many nodes, what they are, who may run on them,
 * how they are replaced. Used by a new pool, by "Edit" and by the
 * new-cluster flow.
 */

import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import React from 'react';
import { useCloister } from '../../api/context';
import { spanWords } from '../../model/format';
import { asIntOrString, FieldProblem, MAX_REPLICAS, poolVersionProblem, problemOf, rolloutWords, schemaOf, TAINT_EFFECTS } from '../../model/poolSpec';
import { setAt } from '../../model/schemaForm';
import { HostedCluster, NodePool, NodePoolSpec, NodeProvider, Taint } from '../../model/types';
import { compareVersions, currentVersion } from '../../model/version';
import { Field, FormSection, KeyValueInput, TextInput } from '../../ui/form';
import { Action, IconAction } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import { Check, More, Pick, Stepper } from './controls';
import { SchemaForm } from './SchemaForm';

/** Seconds with their meaning in words. */
export function Seconds({ id, value, onChange, placeholder, zero }: { id: string; value: number | undefined; onChange: (v: number | undefined) => void; placeholder: number; zero?: string }) {
  const t = useTokens();
  const n = value ?? placeholder;
  return (
    <Box sx={{ display: 'flex', alignItems: 'center', gap: 1 }}>
      <TextField id={id} size="small" type="number" value={value ?? ''} placeholder={String(placeholder)} inputProps={{ min: 0 }} onChange={e => onChange(e.target.value === '' ? undefined : parseInt(e.target.value, 10))} sx={{ width: 120 }} />
      <Box sx={{ fontSize: t.type.small, color: t.muted }}>seconds: {n === 0 && zero ? zero : spanWords(n * 1000)}</Box>
    </Box>
  );
}

/** Texts one per line: SSH keys, commands. */
export function Lines({ id, value, onChange, placeholder, label }: { id: string; value: string[] | undefined; onChange: (v: string[] | undefined) => void; placeholder?: string; label: string }) {
  const t = useTokens();
  // The text as typed: an empty last line is how the next entry begins.
  const [draft, setDraft] = React.useState((value ?? []).join('\n'));
  const clean = (s: string) => s.split('\n').map(x => x.trim()).filter(Boolean);
  const sig = (value ?? []).join('\n');
  React.useEffect(() => setDraft(d => (clean(d).join('\n') === sig ? d : sig)), [sig]);
  return (
    <TextField
      id={id}
      multiline
      minRows={2}
      maxRows={10}
      fullWidth
      size="small"
      value={draft}
      placeholder={placeholder}
      onChange={e => {
        setDraft(e.target.value);
        const next = clean(e.target.value);
        onChange(next.length ? next : undefined);
      }}
      inputProps={{ 'aria-label': label, spellCheck: false, style: { fontFamily: t.font.mono, fontSize: t.type.small } }}
      sx={{ maxWidth: 720 }}
    />
  );
}

function Taints({ value, onChange }: { value: Taint[]; onChange: (v: Taint[] | undefined) => void }) {
  const t = useTokens();
  const put = (next: Taint[]) => onChange(next.length ? next : undefined);
  const edit = (i: number, p: Partial<Taint>) => put(value.map((x, j) => (j === i ? { ...x, ...p } : x)));
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1, maxWidth: 720 }}>
      {value.map((x, i) => (
        <Box key={i} role="group" aria-label={`Taint ${i + 1}`} sx={{ display: 'flex', gap: 1, alignItems: 'center', flexWrap: { xs: 'wrap', sm: 'nowrap' } }}>
          <TextField size="small" value={x.key} placeholder="Key (gpu)" onChange={e => edit(i, { key: e.target.value.trim() })} inputProps={{ 'aria-label': 'Key', spellCheck: false }} sx={{ flex: '1 1 130px' }} />
          <TextField size="small" value={x.value ?? ''} placeholder="Value" onChange={e => edit(i, { value: e.target.value.trim() || undefined })} inputProps={{ 'aria-label': 'Value', spellCheck: false }} sx={{ flex: '1 1 110px' }} />
          <Box sx={{ flex: '2 1 220px', minWidth: 0 }}>
            <Pick label="Effect" value={x.effect} onChange={e => edit(i, { effect: (e ?? 'NoSchedule') as Taint['effect'] })} options={TAINT_EFFECTS} width={400} />
          </Box>
          <IconAction icon="mdi:close" label={`Remove the taint ${x.key || i + 1}`} onClick={() => put(value.filter((_, j) => j !== i))} />
        </Box>
      ))}
      <Box>
        <Action icon="mdi:plus" onClick={() => put([...value, { key: '', effect: 'NoSchedule' }])}>
          Add a taint
        </Action>
      </Box>
      {value.length > 0 && <Box sx={{ fontSize: t.type.small, color: t.muted }}>A taint keeps pods away that do not tolerate it: for nodes with a special purpose, such as a GPU.</Box>}
    </Box>
  );
}

export interface PoolFormProps {
  pool: NodePool;
  onChange: (p: NodePool) => void;
  provider: NodeProvider | undefined;
  cluster: HostedCluster | null;
  problems: FieldProblem[];
  /** Sections of the full form start closed (the new-cluster flow). */
  brief?: boolean;
  idPrefix?: string;
}

export function PoolForm({ pool, onChange, provider, cluster, problems, brief, idPrefix = 'pool' }: PoolFormProps) {
  const t = useTokens();
  const s = pool.spec;
  const set = (path: string, value: unknown) => onChange({ ...pool, spec: setAt(s, path.split('.'), value) as NodePoolSpec });
  const bad = (f: string) => problemOf(problems, f);
  const id = (x: string) => `${idPrefix}-${x}`;
  const within = (...f: string[]) => problems.filter(p => f.some(x => p.field.startsWith(x))).length;
  const n = s.autoscaling?.max ?? s.replicas ?? 1;
  // What the cluster refuses in the provider's settings (a network, a runtime class), shown at the field.
  const beyondSchema = React.useMemo(() => problems.filter(p => p.field.startsWith('parameters.')).map(p => ({ path: p.field.slice('parameters.'.length), text: p.text })), [problems]);
  const rest = (
    <>
      <FormSection title="Kubernetes version">
        <VersionField value={s.kubernetesVersion} onChange={x => set('kubernetesVersion', x)} cluster={cluster} problem={bad('kubernetesVersion')} id={id('version')} />
      </FormSection>
      <FormSection title="Labels and taints" intro="Every node registers with them. Pods choose nodes by label and keep away from taints.">
        <Field id={id('labels')} label="Labels" field="spec.labels" problem={bad('labels')}>
          <KeyValueInput id={id('labels')} value={s.labels} onChange={x => set('labels', x)} keyLabel="Label (team)" valueLabel="Value (web)" />
        </Field>
        <Field id={id('taints')} label="Taints" field="spec.taints" problem={bad('taints')}>
          <Taints value={s.taints ?? []} onChange={x => set('taints', x)} />
        </Field>
      </FormSection>
      <FormSection title="How nodes are replaced" intro={`When the pool changes, ${rolloutWords(s.rollout, n)}`}>
        <Field id={id('surge')} label="Extra nodes meanwhile" field="spec.rollout.maxSurge" problem={bad('rollout.maxSurge')} help="A number, or a share of the pool as 25%. More is faster and takes more room.">
          <TextInput id={id('surge')} value={asText(s.rollout?.maxSurge)} placeholder="1" onChange={x => set('rollout.maxSurge', asIntOrString(x))} mono width={120} />
        </Field>
        <Field id={id('unavailable')} label="Nodes that may be missing" field="spec.rollout.maxUnavailable" problem={bad('rollout.maxUnavailable')} help={provider?.spec.driver === 'metal' ? 'With no spare host, allow 1 here and 0 extra nodes: a host then leaves before it comes back.' : undefined}>
          <TextInput id={id('unavailable')} value={asText(s.rollout?.maxUnavailable)} placeholder="0" onChange={x => set('rollout.maxUnavailable', asIntOrString(x))} mono width={120} />
        </Field>
        <Field id={id('drain')} label="Time to move pods away" field="spec.rollout.drainTimeoutSeconds" problem={bad('rollout.drainTimeoutSeconds')} help="After it, the node goes even if pods are still there. 0: wait forever.">
          <Seconds id={id('drain')} value={s.rollout?.drainTimeoutSeconds} placeholder={600} zero="no limit" onChange={x => set('rollout.drainTimeoutSeconds', x)} />
        </Field>
      </FormSection>
      <FormSection title="Health checks" intro="A node that stops answering is replaced by a new one.">
        <Check label="Replace nodes that stop answering" checked={s.healthCheck?.enabled !== false} onChange={x => set('healthCheck.enabled', x ? undefined : false)} />
        {s.healthCheck?.enabled !== false && (
          <>
            <Field id={id('unhealthy')} label="Silent for" field="spec.healthCheck.unhealthyAfterSeconds" problem={bad('healthCheck.unhealthyAfterSeconds')}>
              <Seconds id={id('unhealthy')} value={s.healthCheck?.unhealthyAfterSeconds} placeholder={300} onChange={x => set('healthCheck.unhealthyAfterSeconds', x)} />
            </Field>
            <Field id={id('startup')} label="Time to join" field="spec.healthCheck.startupTimeoutSeconds" problem={bad('healthCheck.startupTimeoutSeconds')} help="A new node that has not joined after this is made again. Slow disks and networks need more.">
              <Seconds id={id('startup')} value={s.healthCheck?.startupTimeoutSeconds} placeholder={1200} onChange={x => set('healthCheck.startupTimeoutSeconds', x)} />
            </Field>
            <Field id={id('maxunhealthy')} label="Stop above" field="spec.healthCheck.maxUnhealthy" problem={bad('healthCheck.maxUnhealthy')} help="When more nodes than this are silent the cause is likely not the nodes: nothing is replaced.">
              <TextInput id={id('maxunhealthy')} value={asText(s.healthCheck?.maxUnhealthy)} placeholder="40%" onChange={x => set('healthCheck.maxUnhealthy', asIntOrString(x))} mono width={120} />
            </Field>
          </>
        )}
      </FormSection>
      <FormSection title="Access and commands">
        <Field id={id('ssh')} label="SSH keys" field="spec.sshAuthorizedKeys" problem={bad('sshAuthorizedKeys')} help="Public keys, one per line. Without any, nobody signs in to the nodes.">
          <Lines id={id('ssh')} label="SSH keys" value={s.sshAuthorizedKeys} onChange={x => set('sshAuthorizedKeys', x)} placeholder="ssh-ed25519 AAAA... name" />
        </Field>
        <Field id={id('pre')} label="Before the join" field="spec.preJoinCommands" help="Commands each node runs as root before it joins, one per line. Do not put passwords here.">
          <Lines id={id('pre')} label="Commands before the join" value={s.preJoinCommands} onChange={x => set('preJoinCommands', x)} placeholder="sysctl -w vm.max_map_count=262144" />
        </Field>
        <Field id={id('post')} label="After the join" field="spec.postJoinCommands">
          <Lines id={id('post')} label="Commands after the join" value={s.postJoinCommands} onChange={x => set('postJoinCommands', x)} />
        </Field>
      </FormSection>
    </>
  );
  return (
    <Box sx={{ fontSize: t.type.body }}>
      <NodeCount pool={pool} set={set} bad={bad} id={id} metal={provider?.spec.driver === 'metal'} />
      <FormSection title="Each node">
        <SchemaForm schema={schemaOf(provider)} values={s.parameters} onChange={x => set('parameters', x)} cluster={s.clusterName} host={cluster} extra={beyondSchema} />
      </FormSection>
      {brief ? (
        <More label="Version, labels, rollout, health checks, commands" problems={within('kubernetesVersion', 'labels', 'taints', 'rollout', 'healthCheck', 'sshAuthorizedKeys')}>
          {rest}
        </More>
      ) : (
        rest
      )}
    </Box>
  );
}

const asText = (v: number | string | undefined) => (v === undefined ? undefined : String(v));

/** A number of nodes that stays, or bounds for the autoscaler. */
export function NodeCount({ pool, set, bad, id, metal }: { pool: NodePool; set: (path: string, v: unknown) => void; bad: (f: string) => string | null; id: (x: string) => string; metal?: boolean }) {
  const s = pool.spec;
  const auto = s.autoscaling;
  return (
    <>
      {!auto && (
        <Field id={id('replicas')} label="Nodes" field="spec.replicas" problem={bad('replicas')} help={s.replicas === 0 ? 'No nodes: the pool keeps its settings and costs nothing.' : undefined}>
          <Stepper id={id('replicas')} label="Nodes" value={s.replicas} onChange={x => set('replicas', x)} max={MAX_REPLICAS} />
        </Field>
      )}
      {auto && (
        <Field label="Nodes" field="spec.autoscaling" problem={bad('autoscaling.min') ?? bad('autoscaling.max')} help={`It starts with ${s.replicas ?? auto.min}. The autoscaler adds a node when pods find no room, and removes one that stays nearly empty.`}>
          <Box sx={{ display: 'flex', gap: 2, flexWrap: 'wrap', alignItems: 'center' }}>
            <span>From</span>
            <Stepper label="Least nodes" value={auto.min} onChange={x => set('autoscaling.min', x)} max={MAX_REPLICAS} />
            <span>to</span>
            <Stepper label="Most nodes" value={auto.max} onChange={x => set('autoscaling.max', x)} min={1} max={MAX_REPLICAS} />
          </Box>
        </Field>
      )}
      <Check
        label="Let the number of nodes follow the load"
        help={metal ? 'It takes free hosts of the inventory, and gives them back.' : 'The cluster autoscaler sets it between two bounds.'}
        checked={!!auto}
        onChange={x => set('autoscaling', x ? { min: Math.max(1, s.replicas ?? 1), max: Math.max(3, (s.replicas ?? 1) * 2) } : undefined)}
      />
    </>
  );
}

function VersionField({ value, onChange, cluster, problem, id }: { value: string | undefined; onChange: (v: string | undefined) => void; cluster: HostedCluster | null; problem: string | null; id: string }) {
  const v = useCloister();
  const cp = cluster ? currentVersion(cluster) : '';
  const offered = [...new Set([cp, ...(v.config?.status?.kubernetesVersions ?? [])])].filter(x => x && !poolVersionProblem(x, cluster)).sort((a, b) => compareVersions(b, a));
  return (
    <Field id={id} label="Version of the nodes" field="spec.kubernetesVersion" problem={problem} help="Following the control plane means the nodes are replaced after each upgrade of it. A fixed version waits until you move it.">
      <Pick id={id} label="Version of the nodes" value={value} onChange={onChange} empty={`Follows the control plane${cp ? ` (${cp})` : ''}`} options={offered.map(x => ({ value: x, label: `Stay at ${x}` }))} />
    </Field>
  );
}
