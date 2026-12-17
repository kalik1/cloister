/* An object as YAML, without the API server's bookkeeping, to copy or save. */

import Box from '@mui/material/Box';
import yaml from 'js-yaml';
import React from 'react';
import { saveFile } from '../api/files';
import { Obj } from '../model/types';
import { CopyButton } from './Copy';
import { Action, Panel } from './kit';
import { useTokens } from './useTokens';

/** Without managedFields and kubectl's copy of the last apply: nobody reads them. */
export function toYaml(o: Obj): string {
  const c: Obj = JSON.parse(JSON.stringify(o));
  delete c.metadata.managedFields;
  const notes = c.metadata.annotations;
  if (notes) {
    delete notes['kubectl.kubernetes.io/last-applied-configuration'];
    if (!Object.keys(notes).length) delete c.metadata.annotations;
  }
  return yaml.dump(c, { noRefs: true, lineWidth: 120 });
}

export function YamlPanel({ o, title, actions }: { o: Obj; title: string; actions?: React.ReactNode }) {
  const t = useTokens();
  const text = React.useMemo(() => toYaml(o), [o]);
  return (
    <Panel
      title={title}
      dense
      actions={
        <>
          <CopyButton text={text} what="the YAML" />
          <Action icon="mdi:tray-arrow-down" onClick={() => saveFile(`${(o.kind ?? 'object').toLowerCase()}-${o.metadata.name}.yaml`, text, 'application/yaml')}>
            Save
          </Action>
          {actions}
        </>
      }
    >
      <Box component="pre" tabIndex={0} aria-label={title} sx={{ m: 0, p: 2, maxHeight: '70vh', overflow: 'auto', fontFamily: t.font.mono, fontSize: t.type.small, lineHeight: 1.6, '&:focus-visible': { outline: `2px solid ${t.focus}`, outlineOffset: -2 } }}>
        {text}
      </Box>
    </Panel>
  );
}
