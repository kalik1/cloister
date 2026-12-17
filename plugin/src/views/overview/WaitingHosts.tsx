/* Physical machines that enrolled themselves and wait for a person, with what they are. Nothing when there are none. */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { bytes, count, parseQuantity } from '../../model/format';
import { hostHref, hrefFor } from '../../shell/nav';
import { LinkAction, Mono, Panel, When } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';

export function WaitingHosts() {
  const t = useTokens();
  const v = useCloister();
  const waiting = v.hosts.items.filter(h => h.status?.phase === 'Discovered' && !h.spec?.approved);
  if (!waiting.length) return null;
  return (
    <Panel title={`${count(waiting.length, 'machine waits', 'machines wait')} for your approval`} dense actions={waiting.length > 4 ? <LinkAction to={hrefFor('hosts')}>All hosts</LinkAction> : undefined}>
      <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0 }}>
        {waiting.slice(0, 4).map((h, i) => {
          const inv = h.status?.inventory;
          const what = [inv?.manufacturer, inv?.product].filter(Boolean).join(' ');
          const size = [inv?.cpus && count(inv.cpus, 'CPU'), inv?.memory && `${bytes(parseQuantity(inv.memory) ?? 0)} of memory`, inv?.disks?.length && count(inv.disks.length, 'disk')].filter(Boolean).join(', ');
          return (
            <Box component="li" key={h.metadata.name} sx={{ display: 'flex', gap: 1.5, alignItems: 'center', px: 2, py: 1.25, borderTop: i ? `1px solid ${t.rule}` : 'none', flexWrap: 'wrap' }}>
              <Box sx={{ flex: 1, minWidth: 220 }}>
                <Box sx={{ fontSize: t.type.body, fontWeight: 600 }}>{what || 'A physical machine'}</Box>
                <Box sx={{ fontSize: t.type.small, color: t.muted }}>
                  <Mono>{h.metadata.name}</Mono>
                  {size && `, ${size}`}, enrolled <When at={h.metadata.creationTimestamp} now={v.now} />
                </Box>
              </Box>
              <LinkAction to={hostHref(h.metadata.name)}>Review it</LinkAction>
            </Box>
          );
        })}
      </Box>
    </Panel>
  );
}
