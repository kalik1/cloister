/*
 * Get a kubeconfig: a role, a lifetime, then the file, made now by the
 * gateway for the person who asks. It is shown in this dialog only: never
 * stored, never in the activity list. `openKubeconfig(cluster)` opens it
 * from anywhere.
 */

import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import CircularProgress from '@mui/material/CircularProgress';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import React from 'react';
import { errorText } from '../../api/client';
import { saveFile } from '../../api/files';
import { KubeconfigAnswer, KubeconfigRole, newKubeconfig } from '../../api/gateway';
import { useClusterRights } from '../../api/permissions';
import { dateTime, ms, spanWords } from '../../model/format';
import { titleOf } from '../../model/names';
import { HostedCluster } from '../../model/types';
import { useSettings } from '../../shell/settings';
import { CodeBlock } from '../../ui/Copy';
import { openDialog } from '../../ui/dialogs';
import { Field, RadioRows, SelectInput } from '../../ui/form';
import { Action, Mono, Notice } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';

const HOUR = 3600;
export const LIFETIMES = [HOUR, 8 * HOUR, 24 * HOUR, 7 * 24 * HOUR, 30 * 24 * HOUR];

/** The file's name, as the commands under it use it. */
export const kubeconfigFile = (cluster: string, role: KubeconfigRole) => `${cluster}-${role}.kubeconfig`;

/** What to type with the file: for one shell, and for good, next to the clusters the person has already. */
export function kubectlLines(cluster: string, role: KubeconfigRole): string {
  const f = kubeconfigFile(cluster, role);
  return `export KUBECONFIG=$PWD/${f}\nkubectl get nodes`;
}

export function KubeconfigDialog({ c, onClose, initialRole }: { c: HostedCluster; onClose: () => void; initialRole?: KubeconfigRole }) {
  const t = useTokens();
  const name = c.metadata.name;
  const rights = useClusterRights(name);
  const [settings, update] = useSettings();
  const [role, setRole] = React.useState<KubeconfigRole>(initialRole ?? 'viewer');
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const [got, setGot] = React.useState<(KubeconfigAnswer & { role: KubeconfigRole }) | null>(null);
  const reasonOf = (r: KubeconfigRole) => (rights[r === 'admin' ? 'adminKubeconfig' : 'viewerKubeconfig'] === false ? `Your role does not give ${r === 'admin' ? 'administrator' : 'read-only'} kubeconfigs of this cluster` : null);
  const ttl = LIFETIMES.includes(settings.kubeconfigTTL) ? settings.kubeconfigTTL : LIFETIMES[1];
  const get = async () => {
    setBusy(true);
    setError(null);
    try {
      setGot({ ...(await newKubeconfig(name, role, ttl)), role });
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onClose={onClose} maxWidth="sm" fullWidth aria-labelledby="cloister-kubeconfig-title">
      <DialogTitle id="cloister-kubeconfig-title" sx={{ fontSize: t.type.title }}>
        {got ? `A kubeconfig of ${titleOf(c)}` : `Get a kubeconfig of ${titleOf(c)}`}
      </DialogTitle>
      <DialogContent sx={{ display: 'flex', flexDirection: 'column', gap: 1.5 }}>
        {!got ? (
          <>
            <Box sx={{ fontSize: t.type.body, color: t.muted, maxWidth: '65ch' }}>
              A kubeconfig is the file <Mono>kubectl</Mono> and other tools use to reach the cluster. Cloister makes a new one for you, with your name in it.
            </Box>
            <RadioRows<KubeconfigRole>
              name="kubeconfig-role"
              label="What it may do"
              value={role}
              onChange={setRole}
              choices={[
                { value: 'viewer', title: 'Look only', text: 'Read workloads, nodes, logs and events. No Secrets, no changes.', reason: reasonOf('viewer') },
                { value: 'admin', title: 'Everything', text: 'An administrator of the hosted cluster, Secrets included. It gives nothing on this cluster.', reason: reasonOf('admin') },
              ]}
            />
            <Field label="Works for" id="kubeconfig-ttl" help="It cannot be taken back before that, so keep it as short as your work.">
              <SelectInput id="kubeconfig-ttl" value={String(ttl)} onChange={x => x && update({ kubeconfigTTL: Number(x) })} options={LIFETIMES.map(s => ({ value: String(s), label: spanWords(s * 1000) }))} />
            </Field>
            {error && (
              <Notice tone="err" title="No kubeconfig was made">
                {error}
              </Notice>
            )}
          </>
        ) : (
          <>
            <Notice tone="ok" title={got.role === 'admin' ? 'Made, for an administrator' : 'Made, to look only'}>
              It works until {dateTime(ms(got.expiresAt), Date.now())}. It is shown here once and kept nowhere: save it now. Whoever has the file has your rights in the cluster.
            </Notice>
            <Box sx={{ display: 'flex', gap: 1 }}>
              <Action icon="mdi:tray-arrow-down" variant="contained" onClick={() => saveFile(kubeconfigFile(name, got.role), got.kubeconfig, 'application/yaml')}>
                Save {kubeconfigFile(name, got.role)}
              </Action>
            </Box>
            <Box sx={{ fontSize: t.type.body }}>Then, in the folder where you saved it:</Box>
            <CodeBlock label="the kubectl commands" text={kubectlLines(name, got.role)} />
            <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '65ch' }}>The machine you work from must reach {c.status?.endpoint ? <Mono>{c.status.endpoint}</Mono> : "the cluster's address"}.</Box>
          </>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} color="inherit" sx={{ textTransform: 'none' }}>
          {got ? 'Close' : 'Cancel'}
        </Button>
        {!got && (
          <Button onClick={get} variant="contained" disabled={busy || !!reasonOf(role)} startIcon={busy ? <CircularProgress size={14} color="inherit" /> : undefined} sx={{ textTransform: 'none' }}>
            Make the kubeconfig
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}

export function openKubeconfig(c: HostedCluster, role?: KubeconfigRole) {
  openDialog(close => <KubeconfigDialog c={c} onClose={close} initialRole={role} />);
}

/** Why "Get a kubeconfig" is off, or null. */
export function kubeconfigReason(c: HostedCluster, gatewayReason: string | null): string | null {
  if (c.metadata.deletionTimestamp) return 'It is being deleted';
  if (!c.status?.endpoint) return 'Its API server has no address yet';
  return gatewayReason;
}
