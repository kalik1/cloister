/*
 * A part of the CloisterConfig as a form: the parts share the object, so a
 * save sends only what its own tab changed. Creates the object when there
 * is none yet.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { useCloister } from '../../api/context';
import { configEffects, configProblems, configToEdit } from '../../model/clusterSpecConfig';
import { problemOf } from '../../model/poolSpec';
import { setAt } from '../../model/schemaForm';
import { CloisterConfig, CloisterConfigSpec } from '../../model/types';
import { previewChange } from '../../ui/ChangeDialog';
import { Action, Panel } from '../../ui/kit';
import { SaveBar } from '../pools/PoolEditor';

export const CONFIG_REASON = "Your role cannot change Cloister's settings (cloister-admin)";

export interface ConfigForm {
  spec: CloisterConfigSpec;
  set: (path: string, value: unknown) => void;
  bad: (field: string) => string | null;
}

export function ConfigTab({ title, children }: { title: string; children: (f: ConfigForm) => React.ReactNode }) {
  const v = useCloister();
  const live = configToEdit(v.config);
  const [base, setBase] = React.useState<CloisterConfig>(live);
  const [spec, setSpec] = React.useState<CloisterConfigSpec>(base.spec ?? {});
  const same = JSON.stringify(base.spec ?? {}) === JSON.stringify(spec);
  // Somebody else's change shows at once, unless something is being edited here.
  const liveVersion = live.metadata.resourceVersion;
  React.useEffect(() => {
    if (!same || liveVersion === base.metadata.resourceVersion) return;
    setBase(live);
    setSpec(live.spec ?? {});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [liveVersion, same]);
  const problems = configProblems(spec);
  const joined = v.hosts.items.filter(h => h.status?.claimedBy).length;
  const save = () =>
    previewChange({
      title: "Change Cloister's settings",
      op: v.config ? 'update' : 'create',
      before: v.config ? base : undefined,
      after: { ...base, spec },
      action: 'Apply',
      consequences: configEffects(base.spec, spec, joined),
      onDone: r => {
        const next = (r as CloisterConfig | null) ?? { ...base, spec };
        setBase(next);
        setSpec(next.spec ?? {});
      },
    });
  return (
    <Box>
      <Panel title={title}>{children({ spec, set: (path, x) => setSpec(s => setAt(s, path.split('.'), x) as CloisterConfigSpec), bad: f => problemOf(problems, f) })}</Panel>
      <SaveBar problems={problems} reason={v.permissions.manageConfig === false ? CONFIG_REASON : same ? 'Nothing changed yet.' : null}>
        {off => (
          <>
            <Action variant="contained" reason={off} onClick={save}>
              Review the change
            </Action>
            {!same && (
              <Action variant="text" onClick={() => setSpec(base.spec ?? {})}>
                Undo
              </Action>
            )}
          </>
        )}
      </SaveBar>
    </Box>
  );
}
