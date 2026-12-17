/*
 * Join a machine by hand: a command (or a script that also installs what
 * is missing) with a token that ends. Shown in this dialog only.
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
import { JoinTokenAnswer, newJoinToken } from '../../api/gateway';
import { dateTime, ms, spanWords } from '../../model/format';
import { titleOf } from '../../model/names';
import { HostedCluster } from '../../model/types';
import { CodeBlock } from '../../ui/Copy';
import { openDialog } from '../../ui/dialogs';
import { Field, SelectInput } from '../../ui/form';
import { Action, Mono, Notice } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';

/** The gateway gives tokens for ten minutes to a day. */
const LIFETIMES = [3600, 4 * 3600, 24 * 3600];

function JoinDialog({ c, onClose }: { c: HostedCluster; onClose: () => void }) {
  const t = useTokens();
  const [ttl, setTtl] = React.useState(LIFETIMES[0]);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const [got, setGot] = React.useState<JoinTokenAnswer | null>(null);
  const file = `join-${c.metadata.name}.sh`;
  const make = async () => {
    setBusy(true);
    setError(null);
    try {
      setGot(await newJoinToken(c.metadata.name, ttl));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onClose={onClose} maxWidth="md" fullWidth aria-labelledby="cloister-join-title">
      <DialogTitle id="cloister-join-title" sx={{ fontSize: t.type.title }}>
        Join a machine to {titleOf(c)} by hand
      </DialogTitle>
      <DialogContent sx={{ display: 'flex', flexDirection: 'column', gap: 1.5 }}>
        {!got ? (
          <>
            <Box sx={{ fontSize: t.type.body, color: t.muted, maxWidth: '70ch' }}>
              For a machine that no pool makes: a server somewhere else, a virtual machine of another system. Cloister does not repair, upgrade or remove such nodes. For machines of your own, the boot media of Cloister do the whole installation.
            </Box>
            <Field label="The command works for" id="join-ttl" help="After that no new machine can join with it. Those that joined stay.">
              <SelectInput id="join-ttl" value={String(ttl)} onChange={x => x && setTtl(Number(x))} options={LIFETIMES.map(s => ({ value: String(s), label: spanWords(s * 1000) }))} />
            </Field>
            {error && (
              <Notice tone="err" title="No command was made">
                {error}
              </Notice>
            )}
          </>
        ) : (
          <>
            <Notice tone="ok" title="Ready to use">
              It works until {dateTime(ms(got.expiresAt), Date.now())}. It holds a token: whoever has it can add a machine to the cluster. It is shown here once.
            </Notice>
            <Box sx={{ fontSize: t.type.body, fontWeight: 600 }}>On a machine that has nothing yet</Box>
            <Box sx={{ fontSize: t.type.small, color: t.muted, maxWidth: '75ch' }}>
              The script installs containerd, kubelet and kubeadm in the right version, turns swap off and joins. For Ubuntu, Debian, Fedora, RHEL and the systems made from it. Copy it to the machine and run it as root.
            </Box>
            <Box>
              <Action icon="mdi:tray-arrow-down" variant="contained" onClick={() => saveFile(file, got.script, 'text/x-shellscript')}>
                Save {file}
              </Action>
            </Box>
            <CodeBlock label="the command that runs the script" text={`sudo bash ${file}`} />
            <Box sx={{ fontSize: t.type.body, fontWeight: 600 }}>On a machine that has kubeadm {c.status?.version || c.spec.kubernetesVersion}</Box>
            <CodeBlock label="the kubeadm command" text={`sudo ${got.command}`} />
            <Box sx={{ fontSize: t.type.small, color: t.muted }}>
              The machine must reach <Mono>{c.status?.endpoint}</Mono>. It shows in the Nodes tab, under "Joined by hand".
            </Box>
          </>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} color="inherit" sx={{ textTransform: 'none' }}>
          {got ? 'Close' : 'Cancel'}
        </Button>
        {!got && (
          <Button onClick={make} variant="contained" disabled={busy} startIcon={busy ? <CircularProgress size={14} color="inherit" /> : undefined} sx={{ textTransform: 'none' }}>
            Make the command
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}

export const openJoin = (c: HostedCluster) => openDialog(close => <JoinDialog c={c} onClose={close} />);
