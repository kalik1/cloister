/* What the walls of the plans mean: only the kinds that are drawn. On the band. */

import Box from '@mui/material/Box';
import React from 'react';
import { LEVEL_MEANING, LEVEL_WORDS, LEVELS } from '../../model/isolation';
import { IsolationLevel } from '../../model/types';
import { WallSample } from '../../ui/Plan';
import { useTokens } from '../../ui/useTokens';

export function WallLegend({ levels }: { levels: (IsolationLevel | null | undefined)[] }) {
  const t = useTokens();
  const shown = LEVELS.filter(l => levels.includes(l));
  if (!shown.length) return null;
  return (
    <Box sx={{ display: 'flex', gap: 2, flexWrap: 'wrap', alignItems: 'center' }}>
      <span>The wall is what separates the nodes:</span>
      {shown.map(l => (
        <Box key={l} title={LEVEL_MEANING[l]} sx={{ display: 'inline-flex', alignItems: 'center', gap: 0.75, color: t.bandText }}>
          <WallSample level={l} size={20} /> {LEVEL_WORDS[l]}
        </Box>
      ))}
    </Box>
  );
}
