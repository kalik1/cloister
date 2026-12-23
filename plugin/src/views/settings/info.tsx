/* The tabs of the settings that only show: what was found here, the engine, the preferences of this browser, about. */

import Box from '@mui/material/Box';
import Link from '@mui/material/Link';
import React from 'react';
import { GatewayState, useCloister } from '../../api/context';
import { ENGINE_WORDS } from '../../model/attention';
import { offeredVersions } from '../../model/clusterSpec';
import { count, upperFirst } from '../../model/format';
import { HEADLAMP_LIST_CONDITION } from '../../model/headlamp';
import { conditionTone, Tone } from '../../model/phase';
import { CloisterConfig, condition } from '../../model/types';
import { hrefFor, k4allAddonUrl } from '../../shell/nav';
import { useSettings } from '../../shell/settings';
import { Field, RadioRows } from '../../ui/form';
import { Action, KV, LinkAction, Mono, Notice, Panel, RLink } from '../../ui/kit';
import { StateLabel } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { Check, Pick } from '../pools/controls';

interface Finding {
  name: string;
  tone: Tone;
  word: string;
  /** What it gives, or what is missing without it. */
  text: string;
  fix?: { label: string; to: string };
}

/** The list of hosted clusters for Headlamp: kept or not, and where. Off by choice is no fault; a list somebody waits for is. */
export function headlampFinding(config: CloisterConfig | null, asking: number): Finding {
  const name = "Headlamp's list of clusters";
  const list = config?.status?.headlamp;
  if (!list) return { name, tone: 'idle', word: 'Off', text: "Cloister keeps no list of hosted clusters for Headlamp: its chart names no namespace of Headlamp (headlamp.namespace)." };
  const where = `the ConfigMap ${list.namespace}/${list.configMap}`;
  const written = condition(config, HEADLAMP_LIST_CONDITION);
  if (written && written.status !== 'True') return { name, tone: asking ? 'warn' : 'idle', word: 'Not written', text: written.message || `Cloister could not write ${where}.` };
  const n = list.clusters?.length ?? 0;
  return { name, tone: 'ok', word: n ? `${count(n, 'cluster')} listed` : 'Ready', text: `Hosted clusters that ask for it are listed for Headlamp in ${where}, without a credential. Headlamp must mount it.` };
}

export function PlatformTab() {
  const t = useTokens();
  const v = useCloister();
  const p = v.config?.status?.platform;
  if (!p) return <Notice title="Not looked at yet">{v.configs.forbidden ? "Your role cannot read Cloister's settings." : "Cloister's controller reports what it finds here a few seconds after it starts."}</Notice>;
  const vmAddon = v.capabilities.k4all ? k4allAddonUrl('features') : null;
  const findings: Finding[] = [
    {
      name: 'Virtual machines (KubeVirt)',
      tone: p.kubeVirt ? 'ok' : 'warn',
      word: p.kubeVirt ? 'Here' : 'Missing',
      text: p.kubeVirt ? 'Nodes can be virtual machines, each with its own kernel.' : 'Without it, nodes can only be pods or physical machines.',
      fix: !p.kubeVirt && vmAddon ? { label: 'Turn it on in k4all', to: vmAddon } : undefined,
    },
    {
      name: 'Network policies',
      tone: p.networkPolicyEngine ? 'ok' : 'err',
      word: p.networkPolicyEngine ? `Enforced by ${p.networkPolicyEngine}` : 'Not enforced',
      text: p.networkPolicyEngine ? 'Hosted nodes that run here are kept away from this cluster. Physical machines are limited by the firewalls of their own network.' : 'Nodes of hosted clusters can reach the pods of this cluster. Use a network plugin that enforces policies, such as Calico or Cilium.',
    },
    {
      name: 'Load balancer',
      tone: p.loadBalancer ? 'ok' : 'idle',
      word: p.loadBalancer || 'None',
      text: p.loadBalancer ? 'Hosted API servers and their Services can have addresses of their own.' : 'Hosted API servers use a port of this cluster instead. MetalLB or kube-vip would give them addresses.',
    },
    {
      name: 'Names on port 443 (Traefik)',
      tone: p.traefik ? 'ok' : 'idle',
      word: p.traefik ? 'Here' : 'None',
      text: p.traefik ? `Hosted API servers can be published by name${p.ingressDomain ? `, under ${p.ingressDomain}` : ': set a domain under Networks first'}.` : 'Publishing by name needs Traefik.',
    },
    {
      name: 'User namespaces',
      tone: p.userNamespaces ? 'ok' : 'warn',
      word: p.userNamespaces ? 'Work' : 'Missing',
      text: p.userNamespaces ? 'Nodes in pods are not root on this cluster.' : 'Nodes in pods are not available: without user namespaces they would be root here.',
    },
    {
      name: 'Storage',
      tone: p.defaultStorageClass ? 'ok' : 'warn',
      word: p.defaultStorageClass || 'No default class',
      text: p.defaultStorageClass ? 'etcd and node disks use it unless you choose another.' : 'Choose a class under Defaults, or in each cluster.',
    },
    headlampFinding(v.config, v.clusters.items.filter(c => c.spec.access?.listInHeadlamp).length),
  ];
  return (
    <Panel title="What Cloister found here" dense>
      <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0 }}>
        {findings.map((x, i) => (
          <Box component="li" key={x.name} sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', md: '240px 220px minmax(0, 1fr)' }, gap: { xs: 0.25, md: 2 }, px: 2, py: 1.5, borderTop: i ? `1px solid ${t.rule}` : 'none' }}>
            <Box sx={{ fontWeight: 600 }}>{x.name}</Box>
            <StateLabel tone={x.tone} wrap>
              {x.word}
            </StateLabel>
            <Box sx={{ color: t.muted }}>
              {x.text} {x.fix && <RLink to={x.fix.to}>{x.fix.label}</RLink>}
            </Box>
          </Box>
        ))}
      </Box>
      <Box sx={{ px: 2, py: 1.5, borderTop: `1px solid ${t.rule}` }}>
        <KV
          rows={[
            ['k4all', p.k4all ? p.k4allVersion || 'Yes' : 'No: Cloister runs on any Kubernetes'],
            ['Node address', p.nodeAddress ? <Mono key="a">{p.nodeAddress}</Mono> : 'Not found: set one under Networks'],
          ]}
        />
      </Box>
    </Panel>
  );
}

const GATEWAY: Record<GatewayState, [Tone, string]> = {
  checking: ['idle', 'Looking for it'],
  ready: ['ok', 'Ready'],
  missing: ['warn', 'Not installed'],
  unavailable: ['err', 'It does not answer. Look at the Deployment cloister-gateway in cloister-system.'],
  unknown: ['idle', 'Your role cannot tell'],
};

function Part({ name, version, tone, children }: { name: string; version?: string; tone: Tone; children: React.ReactNode }) {
  return (
    <Box component="li" sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', md: '240px 120px minmax(0, 1fr)' }, gap: { xs: 0.25, md: 2 }, px: 2, py: 1.25 }}>
      <Box sx={{ fontWeight: 600 }}>{name}</Box>
      <Mono>{version || '—'}</Mono>
      <StateLabel tone={tone} wrap>
        {children}
      </StateLabel>
    </Box>
  );
}

export function EngineTab() {
  const t = useTokens();
  const v = useCloister();
  const st = v.config?.status;
  const [tone, word] = GATEWAY[v.capabilities.gateway];
  const versions = offeredVersions(v.config);
  return (
    <>
      <Panel title="Parts" dense>
        <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0, '& li:not(:first-of-type)': { borderTop: `1px solid ${t.rule}` } }}>
          {(st?.engine ?? []).map(e => (
            <Part key={e.name} name={e.name === 'cert-manager' ? e.name : upperFirst(ENGINE_WORDS[e.name] ?? e.name)} version={e.version} tone={e.ready ? 'ok' : 'err'}>
              {e.ready ? 'Ready' : e.message || 'Not ready'}
            </Part>
          ))}
          <Part name="Gateway" version={st?.version} tone={tone}>
            {word}
          </Part>
        </Box>
        {!st?.engine?.length && <Box sx={{ px: 2, py: 1.5, color: t.muted }}>{v.configs.forbidden ? "Your role cannot read Cloister's settings." : 'The controller has not reported the other parts yet. Is the Deployment cloister-controller running in cloister-system?'}</Box>}
      </Panel>
      <Panel title="Kubernetes versions it can make">
        <Box sx={{ display: 'flex', gap: 2, flexWrap: 'wrap' }}>{versions.length ? versions.map(x => <Mono key={x}>{x}</Mono>) : 'Not reported yet.'}</Box>
        <Box sx={{ color: t.muted, fontSize: t.type.small, mt: 1 }}>Newer versions come with newer versions of Cloister.</Box>
      </Panel>
      {!!st?.conditions?.length && (
        <Panel title="Conditions">
          <KV
            rows={st.conditions.map(c => [
              c.type,
              <StateLabel key={c.type} tone={conditionTone(c)} wrap>
                {c.status === 'True' ? 'Yes' : c.status === 'False' ? 'No' : 'Not known'}
                {c.message ? `. ${c.message}` : ''}
              </StateLabel>,
            ])}
          />
        </Panel>
      )}
    </>
  );
}

const TTL = [
  { value: 3600, label: '1 hour' },
  { value: 8 * 3600, label: '8 hours' },
  { value: 24 * 3600, label: '1 day' },
  { value: 7 * 24 * 3600, label: '1 week' },
  { value: 30 * 24 * 3600, label: '30 days' },
];

export function PreferencesTab() {
  const v = useCloister();
  const [s, update] = useSettings();
  return (
    <Panel title="Your preferences">
      <Box sx={{ mb: 1 }}>They are kept in this browser, for you only.</Box>
      <Check label="Kubernetes details" help="Field names next to the words, for people who also use kubectl." checked={s.details} onChange={x => update({ details: x })} />
      <Field label="List of clusters">
        <RadioRows<'cards' | 'table'>
          name="layout"
          label="List of clusters"
          value={s.clusterLayout}
          onChange={x => update({ clusterLayout: x })}
          choices={[
            { value: 'cards', title: 'Plans', text: 'A drawing for each cluster, with its walls.' },
            { value: 'table', title: 'Table', text: 'One row each: better for many clusters.' },
          ]}
        />
      </Field>
      <Field id="pref-ttl" label="A kubeconfig works for" help="What the dialog proposes. You can change it each time.">
        <Pick id="pref-ttl" label="A kubeconfig works for" width={220} value={String(s.kubeconfigTTL)} onChange={x => x && update({ kubeconfigTTL: Number(x) })} options={TTL.map(x => ({ value: String(x.value), label: x.label }))} />
      </Field>
      {v.known.names.length > 0 && (
        <Field label="Clusters opened by name">
          <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0 }}>
            {v.known.names.map(n => (
              <Box component="li" key={n} sx={{ display: 'flex', gap: 1, alignItems: 'center' }}>
                <Mono>{n}</Mono>
                <Action variant="text" onClick={() => v.known.remove(n)} aria-label={`Forget ${n}`}>
                  Forget
                </Action>
              </Box>
            ))}
          </Box>
        </Field>
      )}
    </Panel>
  );
}

export function AboutTab() {
  const v = useCloister();
  const st = v.config?.status;
  return (
    <>
      <Panel title="Cloister">
        <Box sx={{ maxWidth: '75ch', mb: 2 }}>Kubernetes clusters inside Kubernetes: the control planes run here as pods, the nodes as virtual machines, pods or physical machines. It stands on Cluster API and Kamaji.</Box>
        <KV
          rows={[
            ['Engine', st?.version ?? 'Not known'],
            ['This console', 'Its version is in the settings of Headlamp, under Plugins'],
            ['Looks after', `${count(v.clusters.items.length, 'cluster')}, ${count(v.pools.items.length, 'pool')}, ${count(v.hosts.items.length, 'physical machine')}`],
            ['License', 'GPL-3.0'],
            [
              'Source',
              <Link key="s" href="https://github.com/kalik1/cloister" target="_blank" rel="noreferrer">
                github.com/kalik1/cloister
              </Link>,
            ],
          ]}
        />
      </Panel>
      <Panel title="First steps">
        <Box sx={{ display: 'flex', gap: 1, flexWrap: 'wrap' }}>
          <LinkAction to={hrefFor('create')}>New cluster</LinkAction>
          <LinkAction to={hrefFor('providers')}>Where nodes can run</LinkAction>
          <LinkAction to={hrefFor('hosts')}>Physical machines</LinkAction>
        </Box>
      </Panel>
    </>
  );
}
