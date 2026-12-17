/* What several views compute from useCloister()'s lists, once per change. */

import React from 'react';
import { Attention, attention } from '../model/attention';
import { useCloister } from './context';

/** Everything that needs attention, worst first (src/model/attention.ts). */
export function useAttention(): Attention[] {
  const v = useCloister();
  // The clock moves ages and expiries; a minute is fine enough for them.
  const minute = Math.floor(v.now / 60_000);
  return React.useMemo(
    () =>
      attention({
        now: minute * 60_000,
        clusters: v.clusters.items,
        pools: v.pools.items,
        providers: v.providers.items,
        hosts: v.hosts.items,
        media: v.media.items,
        config: v.config,
        gatewayDown: v.clusters.items.length > 0 && (v.capabilities.gateway === 'missing' || v.capabilities.gateway === 'unavailable'),
      }),
    [minute, v.clusters, v.pools, v.providers, v.hosts, v.media, v.config, v.capabilities.gateway]
  );
}
