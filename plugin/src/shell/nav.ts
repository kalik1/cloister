/*
 * Cloister is one Headlamp route, /cloister/:view?/:a?/:b?/:c?, so the
 * shell (lists, tasks) stays mounted while you move. The URLs:
 *
 *   /c/<cluster>/cloister                                 overview
 *   /c/<cluster>/cloister/clusters                        hosted clusters
 *   /c/<cluster>/cloister/clusters/<name>[/<tab>[/<c>]]   a hosted cluster (tabs: src/views/cluster/tabs.ts)
 *   /c/<cluster>/cloister/create[/<name>]                 new cluster; with a name, how its creation goes
 *   /c/<cluster>/cloister/pools[/<cluster>/<pool>[/<tab>]], pools/new?cluster=&provider=
 *   /c/<cluster>/cloister/providers[/provider/<name>|/new]
 *   /c/<cluster>/cloister/hosts[/host/<name>[/<tab>]|/media[/new|/item/<name>]]
 *   /c/<cluster>/cloister/settings[/<tab>]
 *   /c/<cluster>/cloister/activity
 */

import { Router } from '@kinvolk/headlamp-plugin/lib';
import { useHistory, useLocation, useParams } from 'react-router-dom';

export const ROUTE_NAME = 'cloister';
export const ROUTE_PATH = '/cloister/:view?/:a?/:b?/:c?';

export type View = 'overview' | 'clusters' | 'create' | 'pools' | 'providers' | 'hosts' | 'activity' | 'settings';

export const VIEWS: View[] = ['overview', 'clusters', 'create', 'pools', 'providers', 'hosts', 'activity', 'settings'];

/** What every view gets from the route: the path segments after it, and the query string. */
export interface ViewProps {
  a?: string;
  b?: string;
  c?: string;
  query: URLSearchParams;
}

export type Query = Record<string, string | undefined>;

export function hrefFor(view: View, a?: string, b?: string, c?: string, query?: Query): string {
  const params: Record<string, string> = {};
  if (view !== 'overview' || a) params.view = view;
  if (a) params.a = a;
  if (a && b) params.b = b;
  if (a && b && c) params.c = c;
  let url: string;
  try {
    url = Router.createRouteURL(ROUTE_NAME, params);
  } catch {
    url = `/cloister${['view', 'a', 'b', 'c']
      .filter(k => params[k])
      .map(k => `/${encodeURIComponent(params[k])}`)
      .join('')}`;
  }
  const q = Object.entries(query ?? {}).filter(([, v]) => v !== undefined && v !== '') as [string, string][];
  return q.length ? `${url}?${new URLSearchParams(q).toString()}` : url;
}

export interface Nav extends ViewProps {
  view: View;
  href: typeof hrefFor;
  go: (view: View, a?: string, b?: string, c?: string, query?: Query) => void;
  /** Opens a URL made by one of the href functions. */
  push: (href: string) => void;
}

function safeDecode(s?: string): string | undefined {
  if (s === undefined) return undefined;
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}

export function useNav(): Nav {
  const p = useParams<{ view?: string; a?: string; b?: string; c?: string }>();
  const loc = useLocation();
  const history = useHistory();
  const view = (VIEWS.includes(p.view as View) ? p.view : 'overview') as View;
  return {
    view,
    a: safeDecode(p.a),
    b: safeDecode(p.b),
    c: safeDecode(p.c),
    query: new URLSearchParams(loc.search),
    href: hrefFor,
    go: (v, a, b, c, q) => history.push(hrefFor(v, a, b, c, q)),
    push: href => history.push(href),
  };
}

/* --------------------------------------------------------- Cloister's pages */

export const clusterHref = (name: string, tab?: string, c?: string, query?: Query) => hrefFor('clusters', name, tab, c, query);
export const createClusterHref = (query?: Query) => hrefFor('create', undefined, undefined, undefined, query);
export const poolHref = (cluster: string, pool: string, tab?: string) => hrefFor('pools', cluster, pool, tab);
export const newPoolHref = (cluster: string, provider?: string) => hrefFor('pools', 'new', undefined, undefined, { cluster, provider });
export const providerHref = (name: string) => hrefFor('providers', 'provider', name);
export const hostHref = (name: string, tab?: string) => hrefFor('hosts', 'host', name, tab);
export const mediaHref = (name?: string) => (name ? hrefFor('hosts', 'media', 'item', name) : hrefFor('hosts', 'media'));

/* ------------------------------------------------- pages outside Cloister */

/** A Headlamp route's URL, or null when no plugin or page registers it. */
export function headlampUrl(route: string, params: Record<string, string>): string | null {
  try {
    const u = Router.createRouteURL(route, params);
    return u && u !== '/' ? u : null;
  } catch {
    return null;
  }
}

/** A hosted cluster as Headlamp's own cluster, once it is in Headlamp's list (spec.access.listInHeadlamp). */
export const headlampClusterUrl = (name: string): string => headlampUrl('cluster', { cluster: name }) ?? `/c/${encodeURIComponent(name)}/`;

/** Pages of the k4all addon's settings Cloister points at, as that plugin addresses them: some are tabs of one page. */
const K4ALL_PAGES = { features: '?tab=features', networking: '?tab=networking', virtualization: '/virtualization' };

/** A page of the k4all addon's settings, when the k4all plugin is loaded. */
export function k4allAddonUrl(page: keyof typeof K4ALL_PAGES): string | null {
  const base = headlampUrl('k4all-settings', {});
  return base ? base.replace(/\/$/, '') + K4ALL_PAGES[page] : null;
}

/** The route Hangar, the sibling console for virtual machines, registers (a VM: view "vm", its namespace, its name). */
const HANGAR_ROUTE = 'hangar';

export interface WorkloadLink {
  /** VirtualMachine, Pod or Host. */
  kind: string;
  namespace: string;
  name: string;
  /** Where its page is; null when this Headlamp has none. */
  href: string | null;
  /** "Open in Hangar", "Open the pod", "Open the host". */
  label: string;
}

/** A machine's workload ("VirtualMachine/<ns>/<name>") as a link to its page: Hangar's, Headlamp's or Cloister's. */
export function workloadLink(workload: string | undefined): WorkloadLink | null {
  const [kind, namespace, name] = (workload ?? '').split('/');
  if (!kind || !name) return null;
  if (kind === 'VirtualMachine') {
    const hangar = headlampUrl(HANGAR_ROUTE, { view: 'vm', a: namespace, b: name });
    const plain = hangar ? null : headlampUrl('customresource', { crd: 'virtualmachines.kubevirt.io', namespace, crName: name });
    return { kind, namespace, name, href: hangar ?? plain, label: hangar ? 'Open in Hangar' : 'Open the virtual machine' };
  }
  if (kind === 'Host') return { kind, namespace, name, href: hostHref(name), label: 'Open the host' };
  if (kind === 'Pod') return { kind, namespace, name, href: headlampUrl('Pod', { namespace, name }), label: 'Open the pod' };
  return { kind, namespace, name, href: null, label: name };
}
