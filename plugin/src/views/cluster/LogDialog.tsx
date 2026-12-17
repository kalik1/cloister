/* The log of a pod in a large dialog. */

import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import React from 'react';
import { LogQuery } from '../../api/podData';
import { Obj } from '../../model/types';
import { podState } from '../../model/workloads';
import { Notice } from '../../ui/kit';
import { PodLogs } from '../../ui/PodLogs';
import { useTokens } from '../../ui/useTokens';

export function LogDialog({ pod, read, onClose }: { pod: Obj; read: (q: LogQuery) => Promise<string>; onClose: () => void }) {
  const t = useTokens();
  const s = podState(pod);
  return (
    <Dialog open onClose={onClose} maxWidth="lg" fullWidth aria-labelledby="cloister-log-title">
      <DialogTitle id="cloister-log-title" sx={{ fontSize: t.type.title, overflowWrap: 'anywhere' }}>
        Log of {pod.metadata.name}
      </DialogTitle>
      <DialogContent>
        {(s.tone === 'err' || s.tone === 'warn') && (
          <Notice tone={s.tone} title={s.word} sx={{ mb: 1 }}>
            {s.message}
          </Notice>
        )}
        <PodLogs pod={pod} read={read} />
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} color="inherit" sx={{ textTransform: 'none' }}>
          Close
        </Button>
      </DialogActions>
    </Dialog>
  );
}
