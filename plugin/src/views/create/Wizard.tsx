/*
 * A new cluster. Four questions with good answers already filled in: its
 * name, its size, where the nodes run, how its API is reached. "All
 * settings" opens every field of the same draft below them, "YAML" shows
 * what is written. The cluster and its first pools are created together,
 * then /cloister/create/<name> follows them.
 */

import Box from '@mui/material/Box';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import ToggleButton from '@mui/material/ToggleButton';
import ToggleButtonGroup from '@mui/material/ToggleButtonGroup';
import yaml from 'js-yaml';
import React from 'react';
import { useCloister } from '../../api/context';
import { saveFile } from '../../api/files';
import { ClusterContext, ClusterDraft, clusterProblems, draftPoolProblems, firstBlocker, newDraft, nodesInside, offeredVersions, renamed, tidy, withProvider, withSize } from '../../model/clusterSpec';
import { PresetId, PRESETS } from '../../model/clusterSpecPresets';
import { count } from '../../model/format';
import { cpNamespace, nodesNamespace, slug } from '../../model/names';
import { blocking, problemOf } from '../../model/poolSpec';
import { getAt, setAt } from '../../model/schemaForm';
import { HostedClusterSpec, NodePool, NodeProvider } from '../../model/types';
import { ListProblem, Loading } from '../../shell/Gate';
import { hrefFor, useNav } from '../../shell/nav';
import { previewChange } from '../../ui/ChangeDialog';
import { CodeBlock } from '../../ui/Copy';
import { Field, RadioRows, Step, TextInput } from '../../ui/form';
import { Action, LinkAction, Mono, Notice, Page, Panel } from '../../ui/kit';
import { bandPrimaryButton } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';
import { Amount, More, Pick, ProblemNotice, Stepper } from '../pools/controls';
import { PoolForm } from '../pools/PoolForm';
import { firstUsable, ProviderCards } from '../pools/providers';
import { AboutFields, ClusterForm, EndpointFields } from './ClusterForm';
import { LanReach } from './LanReach';
import { DraftPools } from './Pools';
import { Summary } from './Summary';
import { useCapacity } from './useCapacity';

type Level = 'simple' | 'all' | 'yaml';
const isPreset = (x: string | null): x is PresetId => PRESETS.some(p => p.id === x);

/** The objects of the draft as they are sent, for the preview and for a file. */
export const draftYaml = (d: ClusterDraft) => [d.cluster, ...d.pools].map(o => yaml.dump(tidy(o), { noRefs: true, lineWidth: 120 })).join('---\n');

export function Wizard() {
  const v = useCloister();
  const ready = v.providers.loaded && v.clusters.loaded && v.configs.loaded;
  if (!ready) return <Loading label="Looking at what this cluster offers…" />;
  return <WizardForm />;
}

function WizardForm() {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const capacity = useCapacity();
  const asked = nav.query.get('size');
  const [size, setSize] = React.useState<PresetId>(isPreset(asked) ? asked : 'try');
  const [level, setLevel] = React.useState<Level>('simple');
  const [touched, setTouched] = React.useState(false);
  const [draft, setDraft] = React.useState<ClusterDraft>(() => {
    const provider = v.providers.items.find(p => p.metadata.name === nav.query.get('provider')) ?? firstUsable(v.providers.items);
    return newDraft({ name: '', config: v.config, provider, preset: isPreset(asked) ? asked : 'try' });
  });
  const ctx: ClusterContext = { config: v.config, clusters: v.clusters.items, providers: v.providers.items, namespaces: v.namespaces.items.map(n => n.metadata.name) };
  const problems = clusterProblems(draft, ctx);
  const poolProblems = draftPoolProblems(draft, ctx);
  const blocker = firstBlocker(draft, ctx);
  const name = draft.cluster.metadata.name;
  const first = draft.pools[0] as NodePool | undefined;
  const provider = v.providers.items.find(p => p.metadata.name === first?.spec.provider);
  const shared = draft.pools.some(p => v.providers.items.find(x => x.metadata.name === p.spec.provider)?.spec.isolation?.level === 'SharedKernel');
  const spec = (path: string, x: unknown) => setDraft(d => ({ ...d, cluster: { ...d.cluster, spec: setAt(d.cluster.spec, path.split('.'), x) as HostedClusterSpec } }));
  const setFirst = (p: NodePool) => setDraft(d => ({ ...d, pools: [p, ...d.pools.slice(1)] }));
  const denied = v.permissions.manageClusters === false ? 'Your role cannot create clusters (cloister-admin)' : null;

  const create = () => {
    setTouched(true);
    if (blocker || denied) return;
    const cluster = tidy(draft.cluster);
    previewChange({
      title: `Create ${cluster.spec.displayName || name}`,
      op: 'create',
      after: cluster,
      others: draft.pools.map(p => ({ op: 'create' as const, after: tidy(p), when: 'after' as const, newNamespace: true })),
      action: 'Create cluster',
      consequences: [
        <>
          Cloister makes the namespaces <Mono>{cpNamespace(name)}</Mono> and <Mono>{nodesNamespace(name)}</Mono>, then etcd and the control plane, then {draft.pools.length === 1 ? 'the pool' : `${draft.pools.length} pools`} of nodes.
        </>,
        'It takes a few minutes. The next page follows each step.',
        ...(shared ? ["You accepted nodes that share this cluster's kernel."] : []),
      ],
      until: { type: 'phase', kind: 'HostedCluster', name, done: ['Ready'], failed: ['Failed'], missingMs: 60_000 },
      onDone: () => nav.push(hrefFor('create', name)),
    });
  };

  const bad = (f: string) => problemOf(problems, f);
  // Nothing is red before the first try: an empty name is not a mistake yet.
  const nameProblem = name || touched ? bad('metadata.name') : null;
  const button = (
    <>
      <Action variant="contained" onClick={create} reason={denied} sx={{ ...bandPrimaryButton(t), width: '100%' }}>
        Review and create
      </Action>
      <Box role="status" sx={{ fontSize: t.type.small, color: t.bandMuted, mt: 1 }}>
        {denied ?? (touched && blocker ? `To fix first: ${blocker}` : 'Nothing is created before you see the YAML and confirm.')}
      </Box>
    </>
  );
  return (
    <Page
      title="New cluster"
      subtitle="A Kubernetes cluster of its own that runs inside this one. Answer four questions, or open all the settings."
      actions={
        <ToggleButtonGroup exclusive size="small" value={level} onChange={(_e, x) => x && setLevel(x)} aria-label="Show">
          {(
            [
              ['simple', 'Simple'],
              ['all', 'All settings'],
              ['yaml', 'YAML'],
            ] as const
          ).map(([id, label]) => (
            <ToggleButton key={id} value={id} sx={{ textTransform: 'none', px: 1.5 }}>
              {label}
            </ToggleButton>
          ))}
        </ToggleButtonGroup>
      }
    >
      <ListProblem list={v.providers} what="the node providers" />
      <Box sx={{ display: 'grid', gridTemplateColumns: { xs: 'minmax(0, 1fr)', lg: 'minmax(0, 1fr) 360px' }, gap: 2.5, alignItems: 'start' }}>
        {level === 'yaml' ? (
          <Panel
            title="What will be written"
            actions={
              <Action icon="mdi:download-outline" reason={name ? null : 'Give the cluster a name first'} onClick={() => saveFile(`${name}.yaml`, draftYaml(draft), 'application/yaml')}>
                Save as a file
              </Action>
            }
          >
            <Box sx={{ mb: 1.5, maxWidth: '75ch' }}>The same objects for Git or kubectl. Apply the cluster first: Cloister makes the namespace of the pools.</Box>
            <CodeBlock label="New cluster as YAML" text={draftYaml(draft)} maxHeight={760} />
          </Panel>
        ) : (
          <Box sx={{ display: 'flex', flexDirection: 'column', gap: 2, minWidth: 0 }}>
            <Panel>
              <Step n={1} title="What is it called?">
                <Field id="cluster-name" label="Name" field="metadata.name" problem={nameProblem} help={name && !nameProblem ? <>Its namespaces will be <Mono>{cpNamespace(name)}</Mono> and <Mono>{nodesNamespace(name)}</Mono>. The name cannot change later.</> : 'Small letters, digits and "-". It cannot change later.'}>
                  <TextInput id="cluster-name" value={name} onChange={x => setDraft(d => renamed(d, (x ?? '').toLowerCase().replace(/[\s_]+/g, '-')))} placeholder="team-blue" mono />
                </Field>
                {level === 'simple' ? (
                  <VersionPick value={draft.cluster.spec.kubernetesVersion} onChange={x => spec('kubernetesVersion', x)} offered={offeredVersions(v.config)} problem={bad('kubernetesVersion')} />
                ) : (
                  <AboutFields value={draft.cluster} problems={problems} onChange={c => setDraft(d => (c.spec.displayName && !d.cluster.metadata.name ? renamed({ ...d, cluster: c }, slug(c.spec.displayName)) : { ...d, cluster: c }))} />
                )}
              </Step>
            </Panel>
            <Panel>
              <Step n={2} title="How big?">
                <RadioRows<PresetId>
                  name="size"
                  label="Size"
                  value={size}
                  onChange={x => {
                    setSize(x);
                    setDraft(d => withSize(d, x, v.providers.items));
                  }}
                  choices={PRESETS.map(p => ({ value: p.id, title: p.title, text: p.summary, extra: <Facts list={p.facts} /> }))}
                />
              </Step>
            </Panel>
            <Panel>
              <Step n={3} title="Where do its nodes run?">
                <ProviderCards name="first-provider" value={first?.spec.provider} onChange={p => setDraft(d => withProvider(d, p, size))} />
                {shared && (
                  <Notice tone="warn" title="These nodes share this cluster's kernel" sx={{ mt: 1.5 }}>
                    They are kept apart by a user namespace, not by a machine of their own. Who breaks out of one is on a node of this cluster. Good for tests and for people you trust; choose virtual machines for anybody else.
                    <FormControlLabel
                      sx={{ display: 'flex', mt: 0.5 }}
                      control={<Checkbox size="small" checked={!!draft.cluster.spec.isolation?.allowSharedKernel} onChange={e => spec('isolation.allowSharedKernel', e.target.checked || undefined)} />}
                      label={<Box sx={{ fontSize: t.type.body, fontWeight: 600 }}>I understand, and I accept it for this cluster</Box>}
                    />
                  </Notice>
                )}
                {level === 'simple' && draft.cluster.spec.isolation?.networkPolicies !== false && nodesInside(draft, v.providers.items) && (
                  <Box sx={{ mt: 1.5 }}>
                    <LanReach value={draft.cluster.spec} onChange={x => setDraft(d => ({ ...d, cluster: { ...d.cluster, spec: x } }))} exceptions problem={bad('isolation.allowedCIDRs')} />
                  </Box>
                )}
                {first && (
                  <Box sx={{ mt: 1.5 }}>
                    {level === 'simple' ? <QuickNode pool={first} onChange={setFirst} provider={provider} /> : <PoolForm pool={first} onChange={setFirst} provider={provider} cluster={draft.cluster} problems={poolProblems[0] ?? []} brief idPrefix="first-pool" />}
                    {level === 'simple' && (
                      <More label="More about the nodes" problems={blocking(poolProblems[0] ?? []).filter(p => p.field !== 'provider' && p.field !== 'metadata.name').length}>
                        <PoolForm pool={first} onChange={setFirst} provider={provider} cluster={draft.cluster} problems={poolProblems[0] ?? []} brief idPrefix="first-pool" />
                      </More>
                    )}
                  </Box>
                )}
              </Step>
            </Panel>
            <Panel>
              <Step n={4} title="How do people reach its API?">
                <EndpointFields value={draft.cluster} problems={problems} onChange={c => setDraft(d => ({ ...d, cluster: c }))} />
              </Step>
            </Panel>
            {level === 'all' && (
              <>
                <DraftPools draft={draft} problems={poolProblems} skipFirst onChange={pools => setDraft(d => ({ ...d, pools }))} />
                <ClusterForm value={draft.cluster} problems={problems} without={['about', 'endpoint']} onChange={c => setDraft(d => ({ ...d, cluster: c }))} />
              </>
            )}
            {level === 'simple' && blocking(problems).some(p => !/^(metadata|kubernetesVersion|endpoint)/.test(p.field)) && (
              <Notice tone="err" title="Something in the settings has to be fixed" action={<Action onClick={() => setLevel('all')}>Open all settings</Action>}>
                {blocking(problems).find(p => !/^(metadata|kubernetesVersion|endpoint)/.test(p.field))!.text}
              </Notice>
            )}
            <ProblemNotice title="Worth knowing" problems={[...problems, ...poolProblems.flat()]} />
          </Box>
        )}
        <Box sx={{ position: { lg: 'sticky' }, top: { lg: 12 }, minWidth: 0 }}>
          <Summary draft={draft} capacity={capacity} actions={button} />
          <Box sx={{ mt: 1, textAlign: 'center' }}>
            <LinkAction to={hrefFor('clusters')} variant="text">
              Cancel
            </LinkAction>
          </Box>
        </Box>
      </Box>
    </Page>
  );
}

function Facts({ list }: { list: string[] }) {
  const t = useTokens();
  return (
    <Box component="ul" sx={{ m: 0, pl: 2.25, fontSize: t.type.small, lineHeight: 1.6 }}>
      {list.map(x => (
        <li key={x}>{x}</li>
      ))}
    </Box>
  );
}

function VersionPick({ value, onChange, offered, problem }: { value: string; onChange: (v: string) => void; offered: string[]; problem: string | null }) {
  return (
    <Field id="cluster-version" label="Kubernetes version" field="spec.kubernetesVersion" problem={problem} help="The newest is a good choice. You can upgrade later, one minor version at a time.">
      {offered.length ? (
        <Pick id="cluster-version" label="Kubernetes version" width={220} value={value} onChange={x => x && onChange(x)} options={offered.map((x, i) => ({ value: x, label: i ? x : `${x} (newest)` }))} />
      ) : (
        <TextInput id="cluster-version" value={value} onChange={x => onChange(x ?? '')} placeholder="v1.34.2" mono width={220} />
      )}
    </Field>
  );
}

/** The three numbers people change most; the rest is under "More". */
function QuickNode({ pool, onChange, provider }: { pool: NodePool; onChange: (p: NodePool) => void; provider?: NodeProvider }) {
  const driver = provider?.spec.driver;
  const known = provider?.spec.parametersSchema?.properties;
  const p = pool.spec.parameters;
  const param = (k: string, x: unknown) => onChange({ ...pool, spec: { ...pool.spec, parameters: setAt(p ?? {}, [k], x) } });
  const cpuKey = driver === 'vm' ? 'cores' : 'cpu';
  const cpu = Number(getAt(p, [cpuKey]) ?? 2);
  const text = (k: string) => (p?.[k] === undefined ? undefined : String(p[k]));
  return (
    <>
      {!pool.spec.autoscaling && (
        <Field label="Nodes" field="NodePool spec.replicas" help={pool.spec.replicas === 1 ? 'One node is fine for tests. With three, workloads survive the loss of one.' : `${count(pool.spec.replicas ?? 1, 'node')} in the pool ${pool.metadata.name}.`}>
          <Stepper label="Nodes" value={pool.spec.replicas} onChange={x => onChange({ ...pool, spec: { ...pool.spec, replicas: x } })} />
        </Field>
      )}
      {(driver === 'vm' || driver === 'pod') && (
        <>
          <Field label="CPUs of each" field={`NodePool spec.parameters.${cpuKey}`}>
            <Stepper label="CPUs of each node" value={isFinite(cpu) ? cpu : undefined} min={1} max={64} onChange={x => param(cpuKey, x === undefined ? undefined : driver === 'vm' ? x : String(x))} />
          </Field>
          <Field label="Memory of each" field="NodePool spec.parameters.memory">
            <Amount label="Memory of each node" value={text('memory')} onChange={x => param('memory', x)} placeholder="4Gi" presets={['4Gi', '8Gi', '16Gi']} />
          </Field>
          {(!known || 'diskSize' in known) && (
            <Field label="Disk of each" field="NodePool spec.parameters.diskSize">
              <Amount label="Disk of each node" value={text('diskSize')} onChange={x => param('diskSize', x)} placeholder="20Gi" presets={['20Gi', '40Gi', '80Gi']} />
            </Field>
          )}
        </>
      )}
    </>
  );
}
