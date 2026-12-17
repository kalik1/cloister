/* The guided upgrade: which version, when the nodes, what stands in the way, what happens, then the preview. */

import Box from '@mui/material/Box';
import Link from '@mui/material/Link';
import React from 'react';
import { useCloister } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { titleOf } from '../../model/names';
import { HostedCluster, NodePool } from '../../model/types';
import { upgradeChange, upgradeChecks, upgradeSteps, upgradeTitle } from '../../model/upgrade';
import { currentVersion, laterVersions, minorOf, proposedTarget, upgradeTargets } from '../../model/version';
import { clusterHref, useNav } from '../../shell/nav';
import { previewChange } from '../../ui/ChangeDialog';
import { RadioRows, Step } from '../../ui/form';
import { Action, LinkAction, Notice, Page, Panel } from '../../ui/kit';
import { Glyph } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';
import { editReason, snapshotNow, snapshotReason } from './actions';
import { upgradeReason } from './ClusterBand';

export function UpgradePage({ c, pools }: { c: HostedCluster; pools: NodePool[] }) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const name = c.metadata.name;
  const rights = useClusterRights(name);
  const offered = v.config?.status?.kubernetesVersions ?? [];
  const from = currentVersion(c);
  const targets = upgradeTargets(from, offered);
  const [chosen, setChosen] = React.useState<string | undefined>(proposedTarget(targets)?.version);
  const [when, setWhen] = React.useState<'now' | 'later'>('now');
  const target = targets.find(x => x.version === chosen) ?? proposedTarget(targets);
  const off = upgradeReason(c, offered, editReason(c, rights));
  const back = <LinkAction to={clusterHref(name)}>Back to the cluster</LinkAction>;
  if (off || !target)
    return (
      <Page title={`Upgrade ${titleOf(c)}`} maxWidth={1000} actions={back}>
        <Notice tone="idle" title={off ?? 'There is nothing to upgrade to'}>
          It runs {from}. Cloister offers the versions it was tested with; new ones come with new versions of Cloister.
        </Notice>
      </Page>
    );
  const checks = upgradeChecks(c, pools, target, v.now);
  const stop = checks.find(x => x.tone === 'err');
  const follow = pools.filter(p => !p.spec.kubernetesVersion);
  const steps = upgradeSteps(c, pools, target, when === 'now');
  const further = laterVersions(from, offered);
  const minor = minorOf(target.version);
  const go = () => {
    const ch = upgradeChange(c, pools, target.version, when === 'now');
    return previewChange({
      title: upgradeTitle(c, target.version),
      op: 'update',
      before: c,
      after: ch.after,
      action: 'Upgrade',
      warning: 'An upgrade goes one way: Kubernetes cannot go back to an older version.',
      consequences: steps.map(s => `${s.title}. ${s.text}`),
      others: ch.pools.map(p => ({ op: 'update' as const, before: p.before, after: p.after, when: 'before' as const })),
      untilFrom: r => ({ type: 'phase', kind: 'HostedCluster', name, done: ['Ready'], failed: ['Failed'], warn: ['Degraded'], generation: r.metadata.generation }),
      onDone: () => nav.push(clusterHref(name)),
    });
  };
  return (
    <Page title={`Upgrade ${titleOf(c)}`} subtitle={`It runs ${from} now.`} maxWidth={1000} actions={back}>
      <Panel>
        <Step n={1} title="To which version">
          <RadioRows
            name="upgrade-version"
            label="Version"
            value={target.version}
            onChange={setChosen}
            choices={targets.map(x => ({
              value: x.version,
              title: x.version,
              text: x.kind === 'patch' ? 'Fixes for the version it runs. Nothing is taken away.' : `The next minor version: new features, and some old APIs may be gone.`,
            }))}
          />
          <Box sx={{ mt: 1, fontSize: t.type.small, color: t.muted, maxWidth: '75ch' }}>
            <Link href={`https://github.com/kubernetes/kubernetes/blob/master/CHANGELOG/CHANGELOG-${minor.replace(/^v/, '')}.md`} target="_blank" rel="noreferrer">
              What is new in {minor}
            </Link>
            {further.length > 0 && `. ${further[0]} comes after it: Kubernetes goes up one minor version at a time.`}
          </Box>
        </Step>
      </Panel>
      {follow.length > 0 && (
        <Panel>
          <Step n={2} title="And the nodes">
            <RadioRows<'now' | 'later'>
              name="upgrade-nodes"
              label="The nodes"
              value={when}
              onChange={setWhen}
              choices={[
                { value: 'now', title: 'Right after the control plane', text: 'Pool by pool, node by node. The usual choice.' },
                { value: 'later', title: 'Later, when I say so', text: `The pools stay at ${from}. You upgrade each from its menu, for example at night.` },
              ]}
            />
          </Step>
        </Panel>
      )}
      <Panel title="Before you start" dense>
        <Box component="ul" sx={{ listStyle: 'none', m: 0, p: 0 }}>
          {checks.map((x, i) => (
            <Box component="li" key={x.id} sx={{ display: 'flex', gap: 1.25, alignItems: 'center', px: 2, py: 1, borderTop: i ? `1px solid ${t.rule}` : 'none', fontSize: t.type.body, flexWrap: 'wrap' }}>
              <Glyph tone={x.tone} size={10} title={x.tone === 'ok' ? 'Fine' : x.tone === 'warn' ? 'Look at it' : 'Stops the upgrade'} />
              <Box sx={{ flex: '1 1 300px', minWidth: 0 }}>{x.text}</Box>
              {x.id === 'snapshot' && x.tone !== 'ok' ? (
                <Action icon="mdi:camera-outline" onClick={() => snapshotNow(c)} reason={snapshotReason(c, rights)}>
                  Take one now
                </Action>
              ) : (
                x.tone !== 'ok' && x.tab && <LinkAction to={clusterHref(name, x.tab)}>Look</LinkAction>
              )}
            </Box>
          ))}
        </Box>
      </Panel>
      <Panel title="What happens">
        <Box component="ol" sx={{ m: 0, pl: 2.5, fontSize: t.type.body, '& li': { mb: 1 }, maxWidth: '75ch' }}>
          {steps.map(s => (
            <li key={s.title}>
              <Box sx={{ fontWeight: 600 }}>{s.title}</Box>
              <Box sx={{ color: t.muted }}>{s.text}</Box>
            </li>
          ))}
        </Box>
      </Panel>
      <Box sx={{ display: 'flex', gap: 1, alignItems: 'center', flexWrap: 'wrap' }}>
        <Action variant="contained" icon="mdi:arrow-up-bold-circle-outline" onClick={go} reason={stop?.text}>
          Review the upgrade to {target.version}
        </Action>
        {stop && <Box sx={{ fontSize: t.type.small, color: t.muted }}>{stop.text}</Box>}
      </Box>
    </Page>
  );
}
