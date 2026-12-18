/* One provider: what it needs, what separates its nodes, the form its schema makes, its pools, its YAML. */

import Box from '@mui/material/Box';
import Link from '@mui/material/Link';
import yaml from 'js-yaml';
import React from 'react';
import { useCloister } from '../../api/context';
import { LEVEL_MEANING } from '../../model/isolation';
import { poolPhase, providerPhase } from '../../model/phase';
import { poolCountWords, schemaOf } from '../../model/poolSpec';
import { summaryRows, Values } from '../../model/schemaForm';
import { NodeProvider } from '../../model/types';
import { ListProblem, Loading } from '../../shell/Gate';
import { hrefFor, newPoolHref, poolHref, useNav } from '../../shell/nav';
import { CodeBlock } from '../../ui/Copy';
import { Action, Columns, Empty, KV, LinkAction, Mono, Notice, Page, Panel, RLink, Stack } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { More } from '../pools/controls';
import { LevelChip, providerFix } from '../pools/providers';
import { SchemaForm } from '../pools/SchemaForm';
import { deleteProvider, deleteReason, poolsOf, PROVIDER_REASON, setEnabled } from './actions';

/** What a provider needs from this cluster, and whether it is there. */
export function Requirements({ p }: { p: NodeProvider }) {
  const t = useTokens();
  const list = p.spec.requirements ?? [];
  const missing = p.status?.missing ?? [];
  // The operator names what is missing in its own words: what belongs to no listed kind is shown after the list.
  const isMissing = (kind: string) => missing.some(m => m.includes(kind));
  const other = missing.filter(m => !list.some(r => m.includes(r.kind)));
  if (!list.length && !missing.length) return <Box sx={{ color: t.muted }}>It needs nothing more than Cloister.</Box>;
  return (
    <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0, display: 'flex', flexDirection: 'column', gap: 1 }}>
      {list.map(r => (
        <li key={`${r.apiVersion}/${r.kind}`}>
          <StateLabel tone={!p.status ? 'idle' : isMissing(r.kind) ? 'warn' : 'ok'}>
            {r.kind}: {!p.status ? 'not checked yet' : isMissing(r.kind) ? 'missing' : 'here'}
          </StateLabel>
          <Box sx={{ fontSize: t.type.small, color: t.muted, pl: 2.25 }}>
            {r.reason} <Mono>{r.apiVersion}</Mono>
          </Box>
        </li>
      ))}
      {other.map(m => (
        <li key={m}>
          <StateLabel tone="warn" wrap>
            {m}: missing
          </StateLabel>
        </li>
      ))}
    </Box>
  );
}

/** The form of a provider's schema, to try: nothing is stored. */
export function FormPreview({ provider }: { provider: NodeProvider }) {
  const t = useTokens();
  const [values, setValues] = React.useState<Values | undefined>(undefined);
  return (
    <>
      <Box sx={{ color: t.muted, mb: 1 }}>What people fill in for a pool on it. Try it: nothing is stored.</Box>
      <SchemaForm schema={schemaOf(provider)} values={values} onChange={setValues} />
      <More label="What the pool would say">
        <CodeBlock label="Parameters as YAML" text={values ? yaml.dump({ parameters: values }) : `# every setting at its default\n${summaryRows(schemaOf(provider), {}).map(r => `# ${r.path}: ${r.words}`).join('\n')}`} />
      </More>
    </>
  );
}

export function ProviderPage({ name }: { name: string }) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const p = v.providers.items.find(x => x.metadata.name === name);
  if (!p)
    return v.providers.loaded ? (
      <Page title={name}>
        <ListProblem list={v.providers} what="the node providers" />
        {!v.providers.error && (
          <Empty icon="mdi:puzzle-remove-outline" title={`There is no provider named ${name}`} action={<LinkAction to={hrefFor('providers')}>All providers</LinkAction>} />
        )}
      </Page>
    ) : (
      <Loading label="Reading the provider…" />
    );
  const ph = providerPhase(p);
  const off = p.spec.enabled === false;
  const fix = providerFix(p, v);
  const pools = poolsOf(v, p);
  const why = p.status?.conditions?.find(c => c.status === 'False')?.message;
  const no = v.permissions.manageProviders === false ? PROVIDER_REASON : null;
  return (
    <Page
      title={p.spec.displayName}
      subtitle={p.spec.description}
      actions={
        <>
          <LinkAction to={newPoolHref('', name)} variant="contained" icon="mdi:plus" reason={off ? 'Turn it on first' : p.status?.ready === false ? 'It misses something' : v.permissions.managePools === false ? 'Your role cannot add pools (cloister-operator)' : null}>
            New pool on it
          </LinkAction>
          <Action reason={no} onClick={() => setEnabled(v, p, off)}>
            {off ? 'Turn on' : 'Turn off'}
          </Action>
          {p.spec.type === 'ClusterAPI' && (
            <>
              <LinkAction to={hrefFor('providers', 'new', undefined, undefined, { edit: name })} icon="mdi:pencil-outline" reason={no}>
                Edit
              </LinkAction>
              <Action color="error" icon="mdi:trash-can-outline" reason={deleteReason(v, p)} onClick={() => deleteProvider(p, () => nav.push(hrefFor('providers')))}>
                Delete
              </Action>
            </>
          )}
        </>
      }
    >
      {!off && p.status?.ready === false && (
        <Notice tone="warn" title="It cannot be used yet" action={fix && fix.to !== hrefFor('providers', 'provider', name) ? <LinkAction to={fix.to}>{fix.label}</LinkAction> : undefined}>
          {why ?? 'Something it needs is missing: see the list below.'}
        </Notice>
      )}
      <Columns min={360}>
        <Stack>
          <Panel title="About">
            <KV
              rows={[
                ['State', <StateLabel key="s" tone={ph.tone}>{ph.word}</StateLabel>],
                ['Comes from', p.spec.type === 'BuiltIn' ? 'Cloister itself' : 'Added here, through Cluster API'],
                ['Name', <Mono key="n">{p.metadata.name}</Mono>],
                p.spec.docsURL && /^https?:\/\//.test(p.spec.docsURL)
                  ? [
                      'Documentation',
                      <Link key="d" href={p.spec.docsURL} target="_blank" rel="noreferrer">
                        {p.spec.docsURL}
                      </Link>,
                    ]
                  : null,
                p.spec.clusterTemplate ? ['Makes for a cluster', <Mono key="c">{p.spec.clusterTemplate.kind}</Mono>] : null,
                p.spec.machineTemplate ? ['Makes for a node', <Mono key="m">{p.spec.machineTemplate.kind}</Mono>] : null,
              ]}
            />
          </Panel>
          <Panel title="Pools that use it">
            {pools.length ? (
              <KV
                rows={pools.map(x => [
                  <RLink key="l" to={poolHref(x.spec.clusterName, x.metadata.name)}>
                    {x.spec.clusterName}/{x.metadata.name}
                  </RLink>,
                  <StateLabel key="s" tone={poolPhase(x).tone}>
                    {poolPhase(x).word}, {poolCountWords(x)}
                  </StateLabel>,
                ])}
              />
            ) : (
              <Box sx={{ color: t.muted }}>None yet.</Box>
            )}
          </Panel>
        </Stack>
        <Panel title="What it needs">
          <Requirements p={p} />
        </Panel>
        <Panel title="What separates its nodes from this cluster">
          <LevelChip level={p.spec.isolation?.level} />
          <Box sx={{ mt: 1 }}>{LEVEL_MEANING[p.spec.isolation?.level]}</Box>
          {p.spec.isolation?.summary && <Box sx={{ color: t.muted, mt: 0.5 }}>{p.spec.isolation.summary}</Box>}
        </Panel>
      </Columns>
      <Panel title="Its form">
        <FormPreview provider={p} />
      </Panel>
      <Panel title="The object in Kubernetes">
        <CodeBlock label="NodeProvider as YAML" text={yaml.dump({ ...p, metadata: { ...p.metadata, managedFields: undefined } }, { skipInvalid: true, noRefs: true, lineWidth: 120 })} maxHeight={480} />
      </Panel>
    </Page>
  );
}
