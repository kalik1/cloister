import { clusterNameProblem, clusterOfNamespace, cpNamespace, nodesNamespace, slug } from './names';

describe('the namespaces of a hosted cluster', () => {
  it.each([
    [cpNamespace('demo'), { cluster: 'demo', part: 'control-plane' }],
    [nodesNamespace('demo'), { cluster: 'demo', part: 'nodes' }],
    ['cloister-system', null],
    ['default', null],
  ])('%s', (ns, want) => expect(clusterOfNamespace(ns)).toEqual(want));
});

describe('names of clusters', () => {
  it.each(['Demo', '-a', 'a_b', '', 'x'.repeat(80)])('refuses "%s"', n => expect(clusterNameProblem(n)).toBeTruthy());
  it('takes a plain name once', () => {
    expect(clusterNameProblem('demo')).toBeNull();
    expect(clusterNameProblem('demo', ['demo'])).toBeTruthy();
  });
  it('makes a name from a title', () => expect(slug('Sviluppo & Test, 2')).toBe('sviluppo-test-2'));
});
