import { clusterProblems } from './clusterSpec';
import { cond, CONFIG, hostedCluster } from './fixtures';
import { headlampBlock, headlampEntry, proxyPathOf, withHeadlamp } from './headlamp';
import { CloisterConfig } from './types';

const SERVER = `https://kubernetes.default.svc${proxyPathOf('demo')}`;
const config = (clusters: string[] = [], ...conditions: ReturnType<typeof cond>[]): CloisterConfig => ({
  ...CONFIG,
  status: { ...CONFIG.status, headlamp: { ...CONFIG.status!.headlamp!, clusters }, conditions },
});
const without: CloisterConfig = { ...CONFIG, status: { ...CONFIG.status, headlamp: undefined } };
const asked = hostedCluster('demo', { access: { listInHeadlamp: true } });

describe('whether a cluster can be listed in Headlamp', () => {
  it('cannot without a list in the status: an older Cloister would drop the field', () => {
    expect(headlampBlock('demo', without)).toMatch(/keeps no list/);
    expect(headlampBlock('demo', null)).toMatch(/keeps no list/);
  });
  it('cannot under the name Headlamp gives this cluster', () => expect(headlampBlock('main', config())).toMatch(/calls this cluster main/));
  it('cannot while Cloister says that it cannot write the list', () => {
    expect(headlampBlock('demo', config([], cond('HeadlampList', 'False', 'There is no namespace headlamp')))).toBe('There is no namespace headlamp');
    expect(headlampBlock('demo', config([], cond('HeadlampList', 'True', 'No hosted cluster is listed')))).toBeNull();
  });
  it('can otherwise, also before it has a name', () => {
    expect(headlampBlock('demo', config())).toBeNull();
    expect(headlampBlock('', config())).toBeNull();
  });
});

describe('where a cluster is on its way into the list', () => {
  it('is off until somebody asks', () => expect(headlampEntry(hostedCluster('demo'), config(['demo']), [{ name: 'demo', server: SERVER }])).toEqual({ state: 'off' }));
  it('is listed when Headlamp shows it at the gateway', () => expect(headlampEntry(asked, config(['demo']), [{ name: 'main' }, { name: 'demo', server: SERVER }])).toEqual({ state: 'listed' }));
  it("does not take somebody else's cluster of that name for it", () => {
    const e = headlampEntry(asked, config(['demo']), [{ name: 'demo', server: 'https://demo.example:6443' }]);
    expect(e.state).toBe('waiting');
  });
  it('waits for Cloister, then for Headlamp, and says where it is', () => {
    expect(headlampEntry(asked, config([]), [])).toEqual({ state: 'waiting', where: 'Cloister has not written it to the list yet.' });
    const e = headlampEntry(asked, config(['demo']), [{ name: 'main' }]);
    expect(e).toMatchObject({ state: 'waiting' });
    expect((e as { where: string }).where).toMatch(/headlamp\/cloister-clusters.*does not mount/);
  });
  it('believes Cloister while Headlamp has not told what it lists', () => expect(headlampEntry(asked, config(['demo']), null)).toEqual({ state: 'listed' }));
  it('is blocked with the reason Cloister gives', () => {
    expect(headlampEntry(asked, config([], cond('HeadlampList', 'False', 'There is no namespace headlamp')), [])).toEqual({ state: 'blocked', reason: 'There is no namespace headlamp' });
    expect(headlampEntry(asked, config(['a'], cond('HeadlampList', 'True', 'Headlamp lists 200 hosted clusters. 3 clusters are not listed: the list holds 200 at most')), [])).toMatchObject({ state: 'blocked' });
    expect(headlampEntry(asked, config(['a'], cond('HeadlampList', 'True', 'Headlamp lists 1 hosted cluster. demo is not listed: a hosted cluster cannot have that name')), [])).toEqual({ state: 'blocked', reason: 'demo is not listed: a hosted cluster cannot have that name' });
    // Another cluster that is left out for its name says nothing about this one.
    expect(headlampEntry(asked, config(['a'], cond('HeadlampList', 'True', 'Headlamp lists 1 hosted cluster. main is not listed: Headlamp calls this cluster main')), [])).toMatchObject({ state: 'waiting' });
    expect(headlampEntry(asked, without, [])).toMatchObject({ state: 'blocked' });
    expect(headlampEntry(hostedCluster('main', { access: { listInHeadlamp: true } }), config(), [])).toMatchObject({ state: 'blocked' });
  });
  it('left the list when it is being deleted', () => {
    const going = { ...asked, metadata: { ...asked.metadata, deletionTimestamp: '2026-12-17T11:00:00Z' } };
    expect(headlampEntry(going, config(['demo']), [{ name: 'main' }])).toMatchObject({ state: 'blocked' });
  });
  it('is listed while Headlamp shows it, whatever Cloister cannot do now', () => {
    // A list that cannot be written still holds what it held: the status goes on naming the cluster, and Headlamp shows it.
    const refused = config(['demo'], cond('HeadlampList', 'False', 'The list could not be written'));
    expect(headlampEntry(asked, refused, [{ name: 'demo', server: SERVER }])).toEqual({ state: 'listed' });
    expect(headlampEntry(asked, without, [{ name: 'demo', server: SERVER }])).toEqual({ state: 'listed' });
    expect(headlampEntry(asked, refused, [{ name: 'main' }])).toMatchObject({ state: 'waiting' });
  });
});

describe('the form', () => {
  const problems = (name: string, existing?: boolean) => {
    const cluster = hostedCluster(name, { access: { listInHeadlamp: true } });
    return clusterProblems({ cluster, pools: [] }, { config: config(), clusters: [], providers: [], existing: existing ? cluster : undefined }).filter(p => p.field === 'access.listInHeadlamp');
  };
  it('refuses a new cluster that asks to be listed under the name Headlamp gives this one', () => {
    expect(problems('main')).toHaveLength(1);
    expect(problems('main')[0].text).toMatch(/calls this cluster main/);
    expect(problems('demo')).toEqual([]);
  });
  it('leaves a cluster that exists alone: its name cannot change', () => expect(problems('main', true)).toEqual([]));
});

describe('the switch', () => {
  it('turns on beside the people, and off without a trace', () => {
    const people = hostedCluster('demo', { access: { viewers: [{ kind: 'User', name: 'ann' }] } });
    const on = withHeadlamp(people, true);
    expect(on.spec.access).toEqual({ viewers: [{ kind: 'User', name: 'ann' }], listInHeadlamp: true });
    expect(withHeadlamp(on, false).spec.access).toEqual({ viewers: [{ kind: 'User', name: 'ann' }] });
    expect(withHeadlamp(withHeadlamp(hostedCluster('demo'), true), false).spec.access).toBeUndefined();
    expect(people.spec.access).toEqual({ viewers: [{ kind: 'User', name: 'ann' }] });
  });
});
