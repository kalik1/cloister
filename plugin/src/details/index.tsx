/*
 * A section in Headlamp's own pages of a Namespace, a Pod and a
 * VirtualMachine that belong to a hosted cluster: which one, what this
 * object is for it, and the way into Cloister. Objects that belong to none
 * get no section.
 *
 * These pages are outside Cloister's app (no useCloister(), no dialog
 * host): the section only reads labels and links. The state of the cluster
 * is read once, and left out when the role cannot read it.
 */

import { CommonComponents, registerDetailsViewSection } from '@kinvolk/headlamp-plugin/lib';
import Box from '@mui/material/Box';
import React from 'react';
import { kget, objPath } from '../api/client';
import { Belongs, belongsTo } from '../model/belongs';
import { titleOf } from '../model/names';
import { clusterPhase } from '../model/phase';
import { API_VERSION, HostedCluster, Obj } from '../model/types';
import { clusterHref, poolHref } from '../shell/nav';
import { LinkAction, Mono } from '../ui/kit';
import { StateLabel } from '../ui/Mark';
import { useTokens } from '../ui/useTokens';

const KINDS = ['Namespace', 'Pod', 'VirtualMachine'];

function useCluster(name: string): HostedCluster | null {
  const [c, setC] = React.useState<HostedCluster | null>(null);
  React.useEffect(() => {
    let alive = true;
    kget<HostedCluster>(objPath(API_VERSION, 'hostedclusters', name))
      .then(x => alive && setC(x))
      .catch(() => undefined);
    return () => {
      alive = false;
    };
  }, [name]);
  return c?.metadata.name === name ? c : null;
}

export function HostedClusterSection({ b }: { b: Belongs }) {
  const t = useTokens();
  const c = useCluster(b.cluster);
  const ph = c ? clusterPhase(c) : null;
  return (
    <CommonComponents.SectionBox title="Hosted cluster">
      <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1, fontSize: t.type.body, py: 1 }}>
        <Box sx={{ display: 'flex', gap: 1.5, alignItems: 'center', flexWrap: 'wrap' }}>
          <span>
            This belongs to the hosted cluster <strong>{c ? titleOf(c) : b.cluster}</strong>
            {b.pool && (
              <>
                , node pool <Mono>{b.pool}</Mono>
              </>
            )}
            .
          </span>
          {ph && <StateLabel tone={ph.tone}>{ph.word}</StateLabel>}
        </Box>
        <Box sx={{ color: t.muted, maxWidth: '75ch' }}>{b.text}</Box>
        <Box sx={{ display: 'flex', gap: 1, flexWrap: 'wrap' }}>
          <LinkAction to={b.machine ? clusterHref(b.cluster, 'nodes', b.machine) : clusterHref(b.cluster)} icon="mdi:select-group">
            Open in Cloister
          </LinkAction>
          {b.pool && <LinkAction to={poolHref(b.cluster, b.pool)}>Its node pool</LinkAction>}
        </Box>
      </Box>
    </CommonComponents.SectionBox>
  );
}

export function registerDetailsSections() {
  registerDetailsViewSection(({ resource }: any) => {
    if (!resource || !KINDS.includes(resource.kind)) return null;
    const o: Obj = resource.jsonData ?? resource;
    const b = belongsTo({ ...o, kind: resource.kind });
    return b ? <HostedClusterSection b={b} /> : null;
  });
}
