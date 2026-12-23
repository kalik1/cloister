/*
 * A stand-in for '@kinvolk/headlamp-plugin/lib' in tests of views: the
 * package gives plugins only types, the real one is inside Headlamp. Use:
 *
 *   vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('<…>/testing/headlamp'));
 *
 * Requests are answered by `answer()`; one nobody answers is a 404, as a
 * cluster without that API gives.
 */

type Answer = (path: string, init: { method?: string; body?: string }, query?: Record<string, string>) => unknown;

let answers: [RegExp, Answer][] = [];
export const requests: { path: string; method: string; body?: any }[] = [];

/** Answers the requests whose path matches; later ones win. */
export function answer(path: RegExp, a: Answer | object | string) {
  answers = [[path, typeof a === 'function' ? (a as Answer) : () => a], ...answers];
}

export function forgetAnswers() {
  answers = [];
  requests.length = 0;
}

export const refusal = (status: number, message: string) => Object.assign(new Error(message), { status });

/** A Kubernetes list as the API server sends it: the items without their kind. */
export const list = (kind: string, items: any[]) => ({ kind: `${kind}List`, metadata: {}, items: items.map(o => Object.fromEntries(Object.entries(o).filter(([k]) => k !== 'kind'))) });

const ROUTES: Record<string, (p: Record<string, string>) => string> = {
  cloister: p => ['/cloister', p.view, p.a, p.b, p.c].filter(Boolean).join('/'),
  Pod: p => `/pods/${p.namespace}/${p.name}`,
  'k4all-settings': () => '/k4all/settings',
  cluster: p => `/c/${p.cluster}/`,
  hangar: p => `/hangar/${p.view}/${p.a}/${p.b}`,
};

export const ApiProxy = {
  clusterRequest: async (path: string, init: { method?: string; body?: string; isJSON?: boolean }, query?: Record<string, string>) => {
    requests.push({ path, method: init.method ?? 'GET', body: init.body ? JSON.parse(init.body) : undefined });
    const hit = answers.find(([re]) => re.test(path));
    if (!hit) throw refusal(404, 'the server could not find the requested resource');
    const out = await hit[1](path, init, query);
    return init.isJSON === false ? { text: async () => String(out) } : out;
  },
};

export const Utils = { getCluster: () => 'lab' };

export const Router = {
  createRouteURL: (name: string, p: Record<string, string> = {}) => {
    if (!ROUTES[name]) throw new Error(`no route ${name}`);
    return ROUTES[name](p);
  },
};

/** The clusters Headlamp lists, as its own configuration has them; null while it has not loaded. */
let clustersConf: Record<string, { name: string; server?: string }> | null = { lab: { name: 'lab', server: 'https://10.96.0.1:443' } };
export function setHeadlampClusters(clusters: { name: string; server?: string }[] | null) {
  clustersConf = clusters && Object.fromEntries(clusters.map(c => [c.name, c]));
}

export const K8s = { ResourceClasses: {}, useClustersConf: () => clustersConf };
export const CommonComponents = { SectionBox: ({ children }: { children: unknown }) => children };
/** The sections registered on Headlamp's details pages, for tests to render. */
export const detailsSections: ((p: { resource: unknown }) => unknown)[] = [];
export const registerDetailsViewSection = (section: (p: { resource: unknown }) => unknown) => void detailsSections.push(section);
