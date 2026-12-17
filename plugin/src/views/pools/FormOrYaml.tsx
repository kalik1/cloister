/* The same settings as a form or as YAML: one switch, one object behind both. */

import Box from '@mui/material/Box';
import ToggleButton from '@mui/material/ToggleButton';
import ToggleButtonGroup from '@mui/material/ToggleButtonGroup';
import React from 'react';
import { YamlInput } from '../../ui/form';

export function FormOrYaml<S extends object>({ spec, onSpec, label, children, rows = 22 }: { spec: S; onSpec: (s: S) => void; label: string; children: React.ReactNode; rows?: number }) {
  const [as, setAs] = React.useState<'form' | 'yaml'>('form');
  return (
    <Box>
      <ToggleButtonGroup exclusive size="small" value={as} onChange={(_e, x) => x && setAs(x)} aria-label="Edit it as" sx={{ mb: 1.5 }}>
        <ToggleButton value="form" sx={{ textTransform: 'none', px: 1.5 }}>
          Form
        </ToggleButton>
        <ToggleButton value="yaml" sx={{ textTransform: 'none', px: 1.5 }}>
          YAML
        </ToggleButton>
      </ToggleButtonGroup>
      {as === 'form' ? children : <YamlInput value={spec} onChange={x => x && typeof x === 'object' && !Array.isArray(x) && onSpec(x as S)} label={label} rows={rows} />}
    </Box>
  );
}
