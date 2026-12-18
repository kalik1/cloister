/*
 * A new provider from YAML (an example, a file, a paste), checked while it
 * is typed, with the form its schema makes beside it. ?edit=<name> opens
 * one that was added before.
 */

import Box from '@mui/material/Box';
import TextField from '@mui/material/TextField';
import yaml from 'js-yaml';
import React from 'react';
import { useCloister } from '../../api/context';
import { deepEqual } from '../../model/patch';
import { blocking, FieldProblem } from '../../model/poolSpec';
import { parseProvider, providerProblems, Starter, STARTERS } from '../../model/schemaFormProvider';
import { NodeProvider } from '../../model/types';
import { Loading } from '../../shell/Gate';
import { hrefFor, providerHref, useNav } from '../../shell/nav';
import { previewChange } from '../../ui/ChangeDialog';
import { Action, Columns, LinkAction, Mono, Notice, Page, Panel } from '../../ui/kit';
import { Glyph } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { ProblemNotice } from '../pools/controls';
import { SaveBar } from '../pools/PoolEditor';
import { LevelChip, ProviderIcon } from '../pools/providers';
import { PROVIDER_REASON } from './actions';
import { FormPreview } from './ProviderPage';

const clean = (p: NodeProvider) => yaml.dump({ apiVersion: p.apiVersion, kind: p.kind, metadata: { name: p.metadata.name }, spec: p.spec }, { noRefs: true, lineWidth: 120 });

export function AddProvider() {
  const v = useCloister();
  const nav = useNav();
  const edit = nav.query.get('edit');
  if (edit && !v.providers.loaded) return <Loading label="Reading the provider…" />;
  return <ProviderEditor key={edit ?? ''} live={edit ? v.providers.items.find(p => p.metadata.name === edit) : undefined} />;
}

function ProviderEditor({ live }: { live?: NodeProvider }) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  // The provider as it was read when the editor opened: the text below was made from it, so the change is
  // counted from it. From the live one, what somebody else changed meanwhile would count as the user's own
  // edit back to the old value, and be written over theirs.
  const [existing] = React.useState(live);
  const changedMeanwhile = !!existing && !!live && live.metadata.resourceVersion !== existing.metadata.resourceVersion && !deepEqual(live.spec, existing.spec);
  const [text, setText] = React.useState(existing ? clean(existing) : '');
  const file = React.useRef<HTMLInputElement>(null);
  const { provider, error } = React.useMemo(() => parseProvider(text), [text]);
  const taken = v.providers.items.map(p => p.metadata.name).filter(n => n !== existing?.metadata.name);
  const problems: FieldProblem[] = React.useMemo(() => {
    if (!provider) return error ? [{ field: '', text: error }] : [];
    const out = providerProblems(provider, taken);
    if (existing && provider.metadata.name !== existing.metadata.name) out.unshift({ field: 'metadata.name', text: `The name stays ${existing.metadata.name}: pools refer to it.` });
    return out;
  }, [provider, error, taken.join(), existing]);
  const stop = blocking(problems);
  // The form is drawn only from a schema that is sound: a broken one would draw half a form.
  const drawable = !!provider?.spec.parametersSchema && !stop.some(p => p.field.startsWith('spec.parametersSchema'));
  const save = () => {
    if (!provider) return;
    previewChange({
      title: existing ? `Change ${provider.spec.displayName}` : `Add ${provider.spec.displayName}`,
      op: existing ? 'update' : 'create',
      before: existing,
      after: existing ? { ...existing, spec: provider.spec } : provider,
      action: existing ? 'Apply' : 'Add provider',
      consequences: existing ? ['Pools that use it are made again from its templates where something changed: their nodes may be replaced.'] : ['Cloister checks that the kinds it needs are in this cluster.', 'New clusters can then run on it.'],
      onDone: () => nav.push(providerHref(provider.metadata.name)),
    });
  };
  const open = async (f: File | undefined) => f && setText(await f.text());
  return (
    <Page title={existing ? `Edit ${existing.spec.displayName}` : 'Add a provider'} subtitle="One object describes it: the kinds it makes, the settings people fill in, and what separates its nodes from this cluster.">
      {changedMeanwhile && (
        <Notice tone="warn" title="Somebody changed this provider while you were editing">
          Your changes are applied on top of theirs. A field that both of you changed is refused when you apply: open the editor again to start from what is there now.
        </Notice>
      )}
      {!existing && (
        <Panel title="Start from">
          <Box sx={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(min(280px, 100%), 1fr))', gap: 2 }}>
            {STARTERS.map(s => (
              <StarterCard key={s.id} s={s} onUse={() => setText(s.yaml)} />
            ))}
            <Box>
              <Box sx={{ fontWeight: 600 }}>A file of yours</Box>
              <Box sx={{ color: t.muted, mb: 1 }}>A NodeProvider in YAML. You can also paste it below.</Box>
              <input ref={file} type="file" accept=".yaml,.yml,.json" hidden onChange={e => open(e.target.files?.[0])} />
              <Action icon="mdi:file-upload-outline" onClick={() => file.current?.click()}>
                Open a file
              </Action>
            </Box>
          </Box>
        </Panel>
      )}
      <Columns min={440}>
        <Panel title="The provider">
          <TextField
            multiline
            fullWidth
            minRows={18}
            maxRows={36}
            value={text}
            onChange={e => setText(e.target.value)}
            placeholder={'apiVersion: cloister.magesgate.com/v1alpha1\nkind: NodeProvider\n…'}
            inputProps={{ 'aria-label': 'NodeProvider as YAML', spellCheck: false, style: { fontFamily: t.font.mono, fontSize: t.type.small, lineHeight: 1.5 } }}
          />
          {text.trim() && (
            <Box component="ul" aria-label="Problems" aria-live="polite" sx={{ listStyle: 'none', m: 0, mt: 1.5, p: 0, display: 'flex', flexDirection: 'column', gap: 0.75 }}>
              {!stop.length && (
                <li>
                  <Glyph tone="ok" /> It can be added.
                </li>
              )}
              {stop.map((p, i) => (
                <li key={i}>
                  <Glyph tone="err" /> {p.field && <Mono>{p.field}</Mono>} {p.text}
                </li>
              ))}
            </Box>
          )}
        </Panel>
        <Panel title="How people will see it">
          {provider && (provider.spec.displayName || provider.metadata.name) ? (
            <>
              <Box sx={{ display: 'flex', gap: 1, alignItems: 'center', mb: 1, flexWrap: 'wrap' }}>
                <ProviderIcon provider={provider} />
                <Box sx={{ fontWeight: 600, fontSize: t.type.section }}>{provider.spec.displayName || provider.metadata.name}</Box>
                <LevelChip level={provider.spec.isolation?.level} />
              </Box>
              <Box sx={{ mb: 2 }}>{provider.spec.description}</Box>
              {drawable ? <FormPreview key={JSON.stringify(provider.spec.parametersSchema)} provider={provider} /> : <Notice>The form shows here once spec.parametersSchema is sound.</Notice>}
            </>
          ) : (
            <Box sx={{ color: t.muted }}>Its name, its isolation and its form show here while you write.</Box>
          )}
        </Panel>
      </Columns>
      <ProblemNotice title="Worth knowing" problems={problems} />
      <SaveBar problems={text.trim() ? problems : []} reason={v.permissions.manageProviders === false ? PROVIDER_REASON : text.trim() ? null : 'Start from an example or paste your YAML.'}>
        {off => (
          <>
            <Action variant="contained" reason={off} onClick={save}>
              Review and {existing ? 'apply' : 'add'}
            </Action>
            <LinkAction to={existing ? providerHref(existing.metadata.name) : hrefFor('providers')} variant="text">
              Cancel
            </LinkAction>
          </>
        )}
      </SaveBar>
    </Page>
  );
}

function StarterCard({ s, onUse }: { s: Starter; onUse: () => void }) {
  const t = useTokens();
  return (
    <Box>
      <Box sx={{ fontWeight: 600 }}>{s.title}</Box>
      <Box sx={{ color: t.muted, mb: 1 }}>{s.text}</Box>
      <Action onClick={onUse}>Use this example</Action>
    </Box>
  );
}
