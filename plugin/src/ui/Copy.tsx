/* A value with a button that copies it and says that it did. */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import IconButton from '@mui/material/IconButton';
import Tooltip from '@mui/material/Tooltip';
import React from 'react';
import { copyText } from '../api/files';
import { Action } from './kit';
import { useTokens } from './useTokens';

function useCopied(): ['idle' | 'done' | 'failed', (text: string) => void] {
  const [st, setSt] = React.useState<'idle' | 'done' | 'failed'>('idle');
  const timer = React.useRef(0);
  React.useEffect(() => () => window.clearTimeout(timer.current), []);
  return [
    st,
    (text: string) => {
      copyText(text).then(ok => {
        setSt(ok ? 'done' : 'failed');
        window.clearTimeout(timer.current);
        timer.current = window.setTimeout(() => setSt('idle'), 2000);
      });
    },
  ];
}

const WORDS = { idle: 'Copy', done: 'Copied', failed: 'The browser refused: select the text and copy it' };

/** An icon that copies `text`; `what` names it for screen readers. */
export function CopyButton({ text, what, color }: { text: string; what: string; color?: string }) {
  const [st, copy] = useCopied();
  return (
    <Tooltip title={WORDS[st]}>
      <IconButton size="small" aria-label={st === 'done' ? `${what} copied` : `Copy ${what}`} onClick={() => copy(text)} sx={{ color, p: 0.5 }}>
        <Icon icon={st === 'done' ? 'mdi:check' : 'mdi:content-copy'} width={15} />
      </IconButton>
    </Tooltip>
  );
}

/** A command or a piece of a file, with its copy button. */
export function CodeBlock({ text, label, maxHeight = 220 }: { text: string; label: string; maxHeight?: number }) {
  const t = useTokens();
  const [st, copy] = useCopied();
  return (
    <Box sx={{ position: 'relative', border: `1px solid ${t.rule}`, borderRadius: `${t.radius.panel}px`, background: t.sunken }}>
      <Box
        component="pre"
        tabIndex={0}
        aria-label={label}
        sx={{ m: 0, p: 1.25, pr: 11, maxHeight, overflow: 'auto', fontFamily: t.font.mono, fontSize: t.type.small, lineHeight: 1.6, whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', '&:focus-visible': { outline: `2px solid ${t.focus}` } }}
      >
        {text}
      </Box>
      <Box sx={{ position: 'absolute', top: 6, right: 8 }}>
        <Action icon={st === 'done' ? 'mdi:check' : 'mdi:content-copy'} variant="text" onClick={() => copy(text)} aria-label={`Copy ${label}`}>
          {st === 'done' ? 'Copied' : 'Copy'}
        </Action>
      </Box>
    </Box>
  );
}
