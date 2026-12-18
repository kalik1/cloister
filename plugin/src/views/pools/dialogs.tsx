/* The small forms of a pool: how many nodes, the autoscaler's bounds, the version. Each ends in the change preview. */

import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import React from 'react';
import { count } from '../../model/format';
import { hostShortage } from '../../model/hosts';
import { blocking, MAX_REPLICAS, poolProblems, poolVersionTargets, problemOf, scaled, withVersion } from '../../model/poolSpec';
import { setAt } from '../../model/schemaForm';
import { Host, HostedCluster, NodePool, NodePoolSpec, NodeProvider } from '../../model/types';
import { currentVersion } from '../../model/version';
import { RadioRows } from '../../ui/form';
import { Notice } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import { previewPool } from './actions';
import { Stepper } from './controls';
import { NodeCount } from './PoolForm';

/** A small dialog whose button goes to the change preview. */
export function FormDialog({ title, children, onClose, onNext, next = 'Preview the change', reason }: { title: string; children: React.ReactNode; onClose: () => void; onNext: () => void; next?: string; reason: string | null }) {
  const t = useTokens();
  const id = React.useId();
  return (
    <Dialog open onClose={onClose} maxWidth="sm" fullWidth aria-labelledby={id}>
      <DialogTitle id={id} sx={{ fontSize: t.type.title }}>
        {title}
      </DialogTitle>
      <DialogContent sx={{ fontSize: t.type.body, lineHeight: 1.55, display: 'flex', flexDirection: 'column', gap: 2 }}>
        {children}
        {reason && (
          <Box role="alert" sx={{ color: 'error.main', fontSize: t.type.small }}>
            {reason}
          </Box>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} color="inherit" sx={{ textTransform: 'none' }}>
          Cancel
        </Button>
        <Button
          variant="contained"
          disabled={!!reason}
          sx={{ textTransform: 'none' }}
          onClick={() => {
            onClose();
            onNext();
          }}
        >
          {next}
        </Button>
      </DialogActions>
    </Dialog>
  );
}

export function ScaleDialog({ pool, provider, hosts, onClose }: { pool: NodePool; provider: NodeProvider | undefined; hosts: Host[]; onClose: () => void }) {
  const now = pool.spec.replicas ?? 1;
  const [n, setN] = React.useState<number | undefined>(now);
  const after = scaled(pool, n ?? now);
  const d = (n ?? now) - now;
  const short = provider?.spec.driver === 'metal' && d > 0 ? hostShortage(hosts, after, provider) : null;
  return (
    <FormDialog
      title={`How many nodes in ${pool.metadata.name}`}
      reason={n === undefined || n > MAX_REPLICAS ? `From 0 to ${MAX_REPLICAS} nodes.` : null}
      onClose={onClose}
      onNext={() => previewPool(pool, after, { title: `Scale ${pool.metadata.name} to ${count(after.spec.replicas ?? 0, 'node')}`, action: 'Scale' })}
    >
      <Stepper label="Nodes" value={n} onChange={setN} max={MAX_REPLICAS} />
      <Box aria-live="polite">{d === 0 ? `It has ${count(now, 'node')} now.` : d > 0 ? `${count(d, 'node')} more than now.` : `${count(-d, 'node')} less than now: the pods there move to the other nodes first.`}</Box>
      {n === 0 && <Notice tone="warn">Without nodes the cluster runs only what other pools can take. The pool keeps its settings.</Notice>}
      {short && <Notice tone="warn">{short}</Notice>}
    </FormDialog>
  );
}

export function AutoscalingDialog({ pool, provider, onClose }: { pool: NodePool; provider: NodeProvider | undefined; onClose: () => void }) {
  const [draft, setDraft] = React.useState(pool);
  // With the provider: some bounds depend on what makes the nodes (physical machines: at least one).
  const problems = poolProblems(draft, { existing: true, provider });
  return (
    <FormDialog
      title={`Autoscaling of ${pool.metadata.name}`}
      reason={blocking(problems).find(p => p.field.startsWith('autoscaling') || p.field === 'replicas')?.text ?? null}
      onClose={onClose}
      onNext={() => previewPool(pool, draft, { title: `Change the autoscaling of ${pool.metadata.name}`, action: 'Apply' })}
    >
      <Box>
        <NodeCount pool={draft} set={(path, x) => setDraft(d => ({ ...d, spec: setAt(d.spec, path.split('.'), x) as NodePoolSpec }))} bad={f => problemOf(problems, f)} id={x => `autoscaling-${x}`} metal={provider?.spec.driver === 'metal'} />
      </Box>
    </FormDialog>
  );
}

const FOLLOW = 'follow';

export function UpgradePoolDialog({ pool, cluster, offered, onClose }: { pool: NodePool; cluster: HostedCluster; offered: string[]; onClose: () => void }) {
  const cp = currentVersion(cluster);
  const now = pool.status?.version || pool.spec.kubernetesVersion;
  const targets = poolVersionTargets(pool, cluster, offered);
  const [to, setTo] = React.useState(FOLLOW);
  const unchanged = to === (pool.spec.kubernetesVersion ?? FOLLOW);
  return (
    <FormDialog
      title={`Version of the nodes of ${pool.metadata.name}`}
      reason={unchanged ? (to === FOLLOW ? 'It follows the control plane already: upgrade the cluster, and the nodes come after.' : 'The pool is at this version already.') : null}
      onClose={onClose}
      onNext={() => previewPool(pool, withVersion(pool, to === FOLLOW ? undefined : to), { title: to === FOLLOW ? `${pool.metadata.name} follows the control plane` : `Move ${pool.metadata.name} to ${to}`, action: 'Apply' })}
    >
      <Box>
        The nodes run {now || 'a version not known yet'}, the control plane {cp}. Nodes may be up to three minor versions older, never newer.
      </Box>
      <RadioRows
        name="pool-version"
        label="Version of the nodes"
        value={to}
        onChange={setTo}
        choices={[
          { value: FOLLOW, title: `Follow the control plane (${cp})`, text: 'The nodes are replaced after each upgrade of the control plane. Nothing to remember.' },
          ...targets.map(x => ({ value: x, title: `Move to ${x} and stay there`, text: x === cp ? 'The version of the control plane now. Later upgrades do not touch the nodes until you move them.' : undefined })),
        ]}
      />
    </FormDialog>
  );
}
