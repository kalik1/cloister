/*
 * How far k4all is with a feature: the components of its ReleaseManifest
 * behind the feature's gate, while the ClusterConfig has the feature on.
 */

export interface K4allPart {
  /** The component's name in the ReleaseManifest. */
  name: string;
  state: 'waiting' | 'running' | 'done' | 'failed';
  /** What k4all's operator says about a part that waits or failed. */
  message?: string;
}

interface Component {
  featureGate?: string;
  management?: string;
  dependsOn?: string[];
}

const STATE: Record<string, K4allPart['state']> = { Installing: 'running', Upgrading: 'running', Installed: 'done', Failed: 'failed' };

/**
 * The parts k4all is installing, in their order. Null when it is not installing the feature: it is off, all of it
 * is there, or somebody else looks after a part (management Unmanaged or Removed).
 *
 * k4all's operator writes the states when it is through with every component, so a first install says nothing for
 * minutes. `begun`: something else shows it is at work, and the first part that is not there is the one it is at.
 */
export function k4allParts(feature: string, config: any, release: any, begun: boolean): K4allPart[] | null {
  if (config?.spec?.features?.[feature]?.enabled !== true) return null;
  const all = Object.entries((release?.spec?.components ?? {}) as Record<string, Component>);
  const ours = all.filter(([, c]) => c.featureGate === feature);
  if (ours.some(([, c]) => (c.management ?? 'Managed') !== 'Managed')) return null;
  const needs = (c: Component) => ours.filter(([n]) => c.dependsOn?.includes(n)).length;
  const parts = ours
    .sort(([, a], [, b]) => needs(a) - needs(b))
    .map(([name]): K4allPart => {
      const st = release.status?.components?.[name];
      const state = STATE[st?.state] ?? 'waiting';
      // "Skipped" is what the operator wrote while the feature was off: it has not come to it yet.
      const says = state === 'failed' || st?.state === 'Pending' ? st.message : undefined;
      return { name, state, ...(says ? { message: says } : {}) };
    });
  if (parts.every(p => p.state === 'done')) return null;
  const next = parts.find(p => p.state !== 'done');
  if (begun && next?.state === 'waiting' && !next.message) next.state = 'running';
  return parts;
}
