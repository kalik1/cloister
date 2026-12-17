/* The disks of a machine, with the one an installation erases marked so that nobody misses it. */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import React from 'react';
import { diskChoices, diskId, diskWords, installTarget, MIN_DISK_BYTES, namesDisk } from '../../model/hosts';
import { quantity } from '../../model/schemaForm';
import { Host } from '../../model/types';
import { Mono } from '../../ui/kit';
import { Chip } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';

/** With `onChoose` the disks are radio buttons; a disk too small cannot be chosen. */
export function Disks({ host, wanted, onChoose }: { host: Host; wanted?: string; onChoose?: (id: string | undefined) => void }) {
  const t = useTokens();
  const name = React.useId();
  const choices = diskChoices(host);
  const target = installTarget(host, wanted);
  const joined = host.status?.phase === 'Joined' || host.status?.phase === 'Rebooting';
  if (!choices.length) return <Box sx={{ color: t.muted }}>{host.status?.inventory ? 'The machine has no disks.' : 'It has not told its disks yet.'}</Box>;
  return (
    <Box {...(onChoose ? { role: 'radiogroup', 'aria-label': 'The disk to erase and install on' } : { component: 'ul', 'aria-label': 'Disks' })} sx={{ listStyle: 'none', m: 0, p: 0, border: `1px solid ${t.rule}`, borderRadius: `${t.radius.panel}px` }}>
      {choices.map(({ disk, reason }, i) => {
        const hit = !!target.disk && namesDisk(target.disk, diskId(disk));
        const off = (quantity(disk.size) ?? 0) < MIN_DISK_BYTES;
        return (
          <Box
            key={disk.name}
            component={onChoose ? 'label' : 'li'}
            sx={{
              display: 'grid',
              gridTemplateColumns: 'auto minmax(0, 1fr) auto',
              gap: 1.5,
              alignItems: 'center',
              px: 1.5,
              py: 1.25,
              borderTop: i ? `1px solid ${t.rule}` : 'none',
              background: hit && !joined ? t.tint.err : 'transparent',
              cursor: onChoose && !off ? 'pointer' : 'default',
              '&:focus-within': onChoose ? { outline: `2px solid ${t.focus}`, outlineOffset: -2 } : undefined,
            }}
          >
            {onChoose ? <input type="radio" name={name} checked={hit} disabled={off} onChange={() => onChoose(diskId(disk))} style={{ accentColor: t.accent, colorScheme: t.dark ? 'dark' : 'light', width: 16, height: 16, margin: 0 }} /> : <Icon icon="mdi:harddisk" width={20} style={{ color: t.muted }} aria-hidden />}
            <Box sx={{ minWidth: 0 }}>
              <Box sx={{ display: 'flex', gap: 1, alignItems: 'baseline', flexWrap: 'wrap' }}>
                <Mono>{disk.name}</Mono>
                <span>{diskWords(disk)}</span>
              </Box>
              {disk.byID && (
                <Box sx={{ fontSize: t.type.small, color: t.muted }}>
                  <Mono muted>{disk.byID}</Mono>
                </Box>
              )}
              {reason && <Box sx={{ fontSize: t.type.small, color: t.muted }}>{reason}</Box>}
              {disk.hasData && !joined && <Box sx={{ fontSize: t.type.small, color: 'warning.main' }}>There is data on it.</Box>}
            </Box>
            {hit && <Chip tone={joined ? 'ok' : 'err'}>{joined ? 'The system is here' : 'Will be ERASED'}</Chip>}
          </Box>
        );
      })}
    </Box>
  );
}
