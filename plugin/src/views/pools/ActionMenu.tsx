/* A menu of actions on one object, from a button or from a row. An entry that is off says why under its name. */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import Divider from '@mui/material/Divider';
import ListItemIcon from '@mui/material/ListItemIcon';
import Menu from '@mui/material/Menu';
import MenuItem from '@mui/material/MenuItem';
import React from 'react';
import { Action, IconAction } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';

export interface ActionEntry {
  icon: string;
  label: string;
  run: () => void;
  off?: string | null;
  danger?: boolean;
}

/** `null` is a line between groups. */
export function ActionMenu({ name, entries, button }: { name: string; entries: (ActionEntry | null)[]; button?: boolean }) {
  const t = useTokens();
  const [at, setAt] = React.useState<HTMLElement | null>(null);
  const open = (e: React.MouseEvent) => {
    // A row opens its page on a click: the menu's own click is not one.
    e.stopPropagation();
    setAt(e.currentTarget as HTMLElement);
  };
  return (
    <>
      {button ? (
        <Action icon="mdi:dots-horizontal" onClick={open} aria-haspopup="menu">
          More
        </Action>
      ) : (
        <IconAction icon="mdi:dots-vertical" label={`More for ${name}`} onClick={open} />
      )}
      <Menu anchorEl={at} open={!!at} onClose={() => setAt(null)} MenuListProps={{ 'aria-label': `Actions for ${name}` }} onClick={e => e.stopPropagation()}>
        {entries.map((e, i) =>
          e ? (
            <MenuItem
              key={e.label}
              aria-disabled={!!e.off}
              onClick={() => {
                if (e.off) return;
                setAt(null);
                e.run();
              }}
              sx={{ opacity: e.off ? 0.65 : 1, color: e.danger && !e.off ? 'error.main' : undefined, alignItems: 'flex-start', maxWidth: 360, whiteSpace: 'normal' }}
            >
              <ListItemIcon sx={{ color: 'inherit', mt: 0.25 }}>
                <Icon icon={e.icon} width={18} />
              </ListItemIcon>
              <Box>
                {e.label}
                {e.off && <Box sx={{ fontSize: t.type.small, color: t.muted }}>{e.off}</Box>}
              </Box>
            </MenuItem>
          ) : (
            <Divider key={i} />
          )
        )}
      </Menu>
    </>
  );
}
