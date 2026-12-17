/*
 * The log of a pod: which container, how much of it, the run before a
 * restart, and following it. `read` fetches the text, so the same panel
 * shows pods of this cluster and, through the gateway, hosted ones.
 */

import Box from '@mui/material/Box';
import FormControlLabel from '@mui/material/FormControlLabel';
import MenuItem from '@mui/material/MenuItem';
import Switch from '@mui/material/Switch';
import TextField from '@mui/material/TextField';
import React from 'react';
import { errorText } from '../api/client';
import { LogQuery } from '../api/podData';
import { Obj } from '../model/types';
import { IconAction, Notice } from './kit';
import { LogViewer } from './LogViewer';
import { useTokens } from './useTokens';

const FOLLOW_EVERY = 4000;
const LINES = [200, 1000, 5000];

/** A pod's containers, the ones that prepare it last. */
export const containersOf = (p: Obj): string[] => [...(p.spec?.containers ?? []), ...(p.spec?.initContainers ?? [])].map((c: any) => c.name);

export function PodLogs({ pod, read, container, height }: { pod: Obj; read: (q: LogQuery) => Promise<string>; container?: string; height?: string }) {
  const t = useTokens();
  const names = containersOf(pod);
  const [chosen, setChosen] = React.useState(container && names.includes(container) ? container : names[0] ?? '');
  const [tailLines, setTail] = React.useState(LINES[1]);
  const [previous, setPrevious] = React.useState(false);
  const [follow, setFollow] = React.useState(true);
  const [gen, setGen] = React.useState(0);
  const [got, setGot] = React.useState<{ text: string | null; error: string | null }>({ text: null, error: null });
  const fn = React.useRef(read);
  fn.current = read;
  const restarted = [...(pod.status?.containerStatuses ?? []), ...(pod.status?.initContainerStatuses ?? [])].some((c: any) => c.name === chosen && c.restartCount > 0);
  const id = `${pod.metadata.namespace}/${pod.metadata.name}`;
  React.useEffect(() => {
    if (!chosen) return;
    let alive = true;
    let timer = 0;
    setGot({ text: null, error: null });
    const go = async () => {
      try {
        const text = await fn.current({ container: chosen, tailLines, previous: previous && restarted });
        if (alive) setGot({ text, error: null });
      } catch (e) {
        if (alive) setGot(p => ({ ...p, error: errorText(e) }));
      }
      if (alive && follow && !previous) timer = window.setTimeout(go, FOLLOW_EVERY);
    };
    go();
    return () => {
      alive = false;
      window.clearTimeout(timer);
    };
  }, [id, chosen, tailLines, previous, restarted, follow, gen]);
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1 }}>
      {got.error && (
        <Notice tone="warn" title="The log could not be read">
          {got.error}
        </Notice>
      )}
      <LogViewer
        text={got.text ?? ''}
        fileName={`${pod.metadata.name}-${chosen}.log`}
        height={height}
        extra={
          <>
            {names.length > 1 && (
              <TextField select size="small" label="Container" value={chosen} onChange={e => setChosen(e.target.value)} sx={{ minWidth: 190 }}>
                {names.map(n => (
                  <MenuItem key={n} value={n}>
                    {n}
                  </MenuItem>
                ))}
              </TextField>
            )}
            <TextField select size="small" label="Lines" value={String(tailLines)} onChange={e => setTail(Number(e.target.value))} sx={{ minWidth: 120 }}>
              {LINES.map(n => (
                <MenuItem key={n} value={String(n)}>
                  The last {n}
                </MenuItem>
              ))}
            </TextField>
            {restarted && <FormControlLabel control={<Switch size="small" checked={previous} onChange={e => setPrevious(e.target.checked)} />} label={<Box sx={{ fontSize: t.type.body }}>Before the restart</Box>} />}
            <FormControlLabel disabled={previous} control={<Switch size="small" checked={follow && !previous} onChange={e => setFollow(e.target.checked)} />} label={<Box sx={{ fontSize: t.type.body }}>Follow</Box>} />
            <IconAction icon="mdi:refresh" label="Read it again" onClick={() => setGen(g => g + 1)} />
          </>
        }
      />
    </Box>
  );
}
