/* A cluster's band: its large plan (the cells open the machines), its state in a sentence, its facts, what can be done. */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import ListItemText from '@mui/material/ListItemText';
import Menu from '@mui/material/Menu';
import MenuItem from '@mui/material/MenuItem';
import Typography from '@mui/material/Typography';
import React from 'react';
import { useCloister } from '../../api/context';
import { useClusterRights } from '../../api/permissions';
import { count, nodesOf } from '../../model/format';
import { headlampBlock } from '../../model/headlamp';
import { isolationSentence, layers, LEVEL_WORDS } from '../../model/isolation';
import { titleOf } from '../../model/names';
import { awaitedNodes, clusterPhase } from '../../model/phase';
import { plain } from '../../model/plain';
import { HostedCluster, NodePool } from '../../model/types';
import { currentVersion, proposedTarget, upgradeTargets } from '../../model/version';
import { useGatewayReason } from '../../shell/Gate';
import { clusterHref, hrefFor, newPoolHref, useNav } from '../../shell/nav';
import { CopyButton } from '../../ui/Copy';
import { Action, Address, Band, KV, LinkAction, Mono, RLink, When } from '../../ui/kit';
import { Glyph } from '../../ui/Mark';
import { Plan } from '../../ui/Plan';
import { bandButton, bandPrimaryButton, tabular } from '../../ui/tokens';
import { useTokens } from '../../ui/useTokens';
import { usePlan } from '../clusters/PlanCard';
import { deleteCluster, deleteReason, editReason, setHeadlamp, setPaused, setProtection, snapshotNow, snapshotReason } from './actions';
import { kubeconfigReason, openKubeconfig } from './kubeconfig';

/** Why "Upgrade" is off, or null. */
export function upgradeReason(c: HostedCluster, offered: string[], edit: string | null): string | null {
  if (edit) return edit;
  if (c.spec.paused) return 'The cluster is paused: resume it first';
  if (c.status?.phase === 'Upgrading') return 'It is being upgraded now';
  if (c.status?.phase === 'Restoring') return 'A snapshot is being restored now';
  if (!upgradeTargets(currentVersion(c), offered).length) return `${currentVersion(c)} is the newest version Cloister offers for it`;
  return null;
}

function MoreMenu({ c, pools }: { c: HostedCluster; pools: NodePool[] }) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const name = c.metadata.name;
  const rights = useClusterRights(name);
  const [anchor, setAnchor] = React.useState<HTMLElement | null>(null);
  const edit = editReason(c, rights);
  const item = (label: string, reason: string | null, run: () => unknown, danger = false) => (
    <MenuItem
      key={label}
      disabled={!!reason}
      onClick={() => {
        setAnchor(null);
        run();
      }}
      sx={{ color: danger ? 'error.main' : undefined }}
    >
      {/* The reason is in the item itself: a disabled item shows no tooltip to a keyboard or a screen reader. */}
      <ListItemText primary={label} secondary={reason} primaryTypographyProps={{ fontSize: t.type.body }} secondaryTypographyProps={{ fontSize: t.type.small, sx: { whiteSpace: 'normal', maxWidth: 300 } }} />
    </MenuItem>
  );
  return (
    <>
      <Button size="small" variant="outlined" aria-haspopup="menu" aria-expanded={!!anchor} endIcon={<Icon icon="mdi:chevron-down" width={17} />} onClick={e => setAnchor(e.currentTarget)} sx={{ textTransform: 'none', fontWeight: 600, ...bandButton(t) }}>
        More
      </Button>
      <Menu anchorEl={anchor} open={!!anchor} onClose={() => setAnchor(null)}>
        {item('Edit the cluster', edit, () => nav.push(clusterHref(name, 'edit')))}
        {item('Add a node pool', c.metadata.deletionTimestamp ? 'It is being deleted' : rights.pools === false ? 'Your role cannot add pools to this cluster' : null, () => nav.push(newPoolHref(name)))}
        {item('Take an etcd snapshot now', snapshotReason(c, rights), () => snapshotNow(c))}
        {item(c.spec.paused ? 'Resume it' : 'Pause it', edit, () => setPaused(c, !c.spec.paused))}
        {item(c.spec.deletionProtection ? 'Stop protecting it from deletion' : 'Protect it from deletion', edit, () => setProtection(c, !c.spec.deletionProtection))}
        {c.spec.access?.listInHeadlamp
          ? item("Take it off Headlamp's list of clusters", edit, () => setHeadlamp(c, false))
          : item('List it in Headlamp', edit ?? headlampBlock(name, v.config), () => setHeadlamp(c, true))}
        {item('Delete the cluster', deleteReason(c, rights), () => deleteCluster(c, pools, v.hosts.items, () => nav.push(hrefFor('clusters'))), true)}
      </Menu>
    </>
  );
}

export function ClusterBand({ c, pools }: { c: HostedCluster; pools: NodePool[] }) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const name = c.metadata.name;
  const plan = usePlan(c, pools);
  const ph = clusterPhase(c);
  const rights = useClusterRights(name);
  const gateway = useGatewayReason();
  const offered = v.config?.status?.kubernetesVersions ?? [];
  const next = proposedTarget(upgradeTargets(currentVersion(c), offered));
  const wall = isolationSentence(layers(c, pools, v.providers.items, v.config?.status?.platform), plan.level);
  const nodes = c.status?.nodes;
  // With some nodes ready it can run things already.
  const awaited = !!awaitedNodes(c) && !nodes?.ready;
  // Until it is up, the page of its creation says more than any tab here.
  const starting = !c.metadata.deletionTimestamp && (!c.status?.phase || c.status.phase === 'Pending' || c.status.phase === 'Provisioning');
  const noUpgrade = upgradeReason(c, offered, editReason(c, rights));
  return (
    <Band label={`Cluster ${titleOf(c)}`}>
      <Box sx={{ display: 'flex', gap: { xs: 2, md: 3.5 }, alignItems: 'flex-start', flexWrap: 'wrap' }}>
        <Box sx={{ mx: { xs: 'auto', sm: 0 } }}>
          <Plan plan={plan} size={200} onCell={x => x.machine && nav.push(clusterHref(name, 'nodes', x.machine))} />
          {plan.per > 1 && <Box sx={{ mt: 0.5, fontSize: t.type.small, color: t.bandMuted, textAlign: 'center' }}>Each cell is up to {plan.per} nodes</Box>}
        </Box>
        <Box sx={{ flex: '1 1 420px', minWidth: 0 }}>
          <Box sx={{ display: 'flex', gap: 1, alignItems: 'flex-start', flexWrap: 'wrap' }}>
            <Box sx={{ flex: '1 1 240px', minWidth: 0 }}>
              <Box sx={{ fontSize: t.type.small, color: t.bandMuted }}>
                Hosted cluster <Mono>{name}</Mono>, made <When at={c.metadata.creationTimestamp} now={v.now} />
              </Box>
              <Typography component="h1" sx={{ fontSize: t.type.verdict, fontWeight: 500, lineHeight: 1.3, overflowWrap: 'anywhere' }}>
                {titleOf(c)}
              </Typography>
            </Box>
            <Box sx={{ display: 'flex', gap: 1, flexWrap: 'wrap' }}>
              <Action icon="mdi:key-variant" variant="contained" onClick={() => openKubeconfig(c)} reason={kubeconfigReason(c, gateway)} sx={bandPrimaryButton(t)}>
                Get a kubeconfig
              </Action>
              <LinkAction to={clusterHref(name, 'upgrade')} icon="mdi:arrow-up-bold-circle-outline" reason={noUpgrade} sx={bandButton(t)}>
                Upgrade
              </LinkAction>
              <MoreMenu c={c} pools={pools} />
            </Box>
          </Box>
          <Box sx={{ display: 'flex', gap: 1, alignItems: 'flex-start', mt: 1 }}>
            <Box sx={{ pt: 0.25 }}>
              <Glyph tone={ph.tone} size={11} />
            </Box>
            <Box sx={{ fontSize: t.type.body, maxWidth: '75ch', overflowWrap: 'anywhere' }}>
              <strong>{ph.word}.</strong>{awaited && ' Its API server answers, but nothing can run in it before a node is ready.'} {!awaited && plain(c.status?.message)}
              {starting && (
                <Box component="span" sx={{ ml: 0.75, '& a': { color: t.bandText, textDecoration: 'underline' } }}>
                  <RLink to={hrefFor('create', name)}>Follow each step</RLink>
                </Box>
              )}
            </Box>
          </Box>
          {c.spec.description && <Box sx={{ mt: 0.5, color: t.bandMuted, fontSize: t.type.body, maxWidth: '75ch' }}>{c.spec.description}</Box>}
          <Box sx={{ mt: 1.75, ...tabular, '& a': { color: t.bandText, textDecoration: 'underline' } }}>
            <KV
              onBand
              labelWidth={120}
              rows={[
                [
                  'Address',
                  c.status?.endpoint ? (
                    <Box component="span" sx={{ display: 'inline-flex', alignItems: 'center', gap: 0.25 }}>
                      <Address url={c.status.endpoint} /> <CopyButton text={c.status.endpoint} what="the address" color={t.bandMuted} />
                    </Box>
                  ) : (
                    'Not known yet'
                  ),
                ],
                [
                  'Version',
                  <>
                    {currentVersion(c)}
                    {next && !noUpgrade && (
                      <>
                        , <RLink to={clusterHref(name, 'upgrade')}>{next.version} is out</RLink>
                      </>
                    )}
                  </>,
                ],
                ['Nodes', nodes && (nodes.desired || nodes.ready) ? `${nodesOf(nodes.ready, nodes.desired)} ready, in ${count(pools.length || c.status?.pools || 0, 'pool')}` : 'None yet'],
                ['Separated by', plan.level ? <>{LEVEL_WORDS[plan.level]}. {wall}</> : wall],
              ]}
            />
          </Box>
        </Box>
      </Box>
    </Band>
  );
}
