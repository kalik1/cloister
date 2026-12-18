vi.mock('./client', () => ({
  kget: () => Promise.reject(new Error('not used: the tests pass their own reader')),
  objPath: (apiVersion: string, plural: string, name?: string, namespace?: string) => `/apis/${apiVersion}${namespace ? `/namespaces/${namespace}` : ''}/${plural}${name ? `/${name}` : ''}`,
}));

import { checkUntil, Until } from '../model/tasks';
import { HostedCluster, NodePool } from '../model/types';
import { FORBIDDEN, listOf } from './fixtureData';
import { lookupFrom } from './lookup';
import { Named, NONE_NAMED, readNamed, taskLists } from './named';

const API = 'cloister.magesgate.com/v1alpha1';
const cluster = (name: string, paused = false): HostedCluster => ({ apiVersion: API, kind: 'HostedCluster', metadata: { name }, spec: { paused }, status: { phase: 'Ready' } }) as unknown as HostedCluster;
const pool = (name: string, of: string): NodePool => ({ apiVersion: API, kind: 'NodePool', metadata: { name, namespace: `cloister-${of}` }, spec: {} }) as unknown as NodePool;
const refuse = (status: number) => Promise.reject(Object.assign(new Error(String(status)), { status }));

/** An API server that holds these objects; `broken` paths answer 500. */
const server = (clusters: HostedCluster[], pools: NodePool[], broken: RegExp = /^$/) =>
  async function get<T>(path: string): Promise<T> {
    if (broken.test(path)) return refuse(500);
    const one = /\/hostedclusters\/([^/]+)$/.exec(path);
    if (one) return (clusters.find(c => c.metadata.name === one[1]) as T) ?? refuse(404);
    const ns = /\/namespaces\/([^/]+)\/nodepools$/.exec(path);
    return { items: pools.filter(p => p.metadata.namespace === ns?.[1]) } as T;
  };

describe('readNamed', () => {
  it('reads each cluster and its pools, and says which reads answered', async () => {
    const n = await readNamed(['demo', 'gone', 'down'], server([cluster('demo'), cluster('down')], [pool('workers', 'demo')], /hostedclusters\/down$|cloister-gone\/nodepools$/));
    expect(n.clusters.map(c => c.metadata.name)).toEqual(['demo']);
    expect(n.pools.map(p => p.metadata.name)).toEqual(['workers']);
    expect(n.loaded).toBe(true);
    // "gone" answered with not found; the read of "down" failed: nothing is known of it.
    expect(n.clustersRead).toEqual(['demo', 'gone']);
    expect(n.namespacesRead).toEqual(['cloister-demo', 'cloister-down']);
  });
});

describe('what tasks look into when the role cannot list hosted clusters', () => {
  const lists = (clusters = FORBIDDEN, pools = FORBIDDEN) =>
    new Map([
      ['HostedCluster', clusters],
      ['NodePool', pools],
      ['Host', listOf([])],
    ]);
  const named: Named = { clusters: [cluster('demo', true)], pools: [pool('workers', 'demo')], loaded: true, clustersRead: ['demo', 'gone'], namespacesRead: ['cloister-demo'] };
  const get = lookupFrom(taskLists(lists(), named));

  it.each<[string, string, string | undefined, string, 'object' | 'null' | 'undefined']>([
    ['a cluster read by name', 'HostedCluster', undefined, 'demo', 'object'],
    ['a cluster the API server said is not there', 'HostedCluster', undefined, 'gone', 'null'],
    ['a cluster whose read failed, or that was never opened', 'HostedCluster', undefined, 'other', 'undefined'],
    ['a pool of a named cluster', 'NodePool', 'cloister-demo', 'workers', 'object'],
    ['a pool that is not in a namespace that was listed', 'NodePool', 'cloister-demo', 'gpu', 'null'],
    ['a pool of a namespace that was not listed', 'NodePool', 'cloister-other', 'workers', 'undefined'],
    ['a kind that is listed as ever', 'Host', 'cloister-system', 'm1', 'null'],
  ])('%s', (_what, kind, namespace, name, is) => {
    const o = get(kind, namespace, name);
    expect(o === undefined ? 'undefined' : o === null ? 'null' : 'object').toBe(is);
  });

  it('a task on a cluster opened by name ends when the cluster says so', () => {
    const paused: Until = { type: 'field', kind: 'HostedCluster', name: 'demo', path: 'spec.paused', value: true };
    expect(checkUntil(paused, get, 5_000)).toMatchObject({ status: 'done' });
    expect(checkUntil({ type: 'gone', kind: 'HostedCluster', name: 'gone' }, get, 5_000)).toMatchObject({ status: 'done', message: 'Deleted' });
    expect(checkUntil({ type: 'gone', kind: 'HostedCluster', name: 'other' }, get, 5_000)).toBeNull();
  });

  it('nothing is known before the first read, and lists the role can read are used as they are', () => {
    expect(lookupFrom(taskLists(lists(), NONE_NAMED))('HostedCluster', undefined, 'demo')).toBeUndefined();
    const listed = lookupFrom(taskLists(lists(listOf([cluster('listed')]), listOf([])), named));
    expect(listed('HostedCluster', undefined, 'listed')).toBeTruthy();
    expect(listed('HostedCluster', undefined, 'demo')).toBeNull();
    // Clusters by name, pools listed: the pools come from their list.
    expect(lookupFrom(taskLists(lists(FORBIDDEN, listOf([pool('listed', 'demo')])), named))('NodePool', 'cloister-demo', 'listed')).toBeTruthy();
  });
});
