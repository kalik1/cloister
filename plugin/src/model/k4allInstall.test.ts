import { k4allParts } from './k4allInstall';

const on = { spec: { features: { cloister: { enabled: true } } } };
const spec = (over: object = {}) => ({
  components: {
    cloister: { featureGate: 'cloister', dependsOn: ['cloister-engine'] },
    'cloister-engine': { featureGate: 'cloister', dependsOn: ['cert-manager'], ...over },
    'rook-ceph': { featureGate: 'rook' },
    'cert-manager': {},
  },
});
const parts = (status: object, begun = false) => k4allParts('cloister', on, { spec: spec(), status: { components: status } }, begun);
const done = { state: 'Installed', message: 'installed successfully' };

describe('k4allParts', () => {
  it.each([
    ['the feature is off', { spec: { features: { cloister: { enabled: false } } } }, { spec: spec() }],
    ['the feature was never set', { spec: {} }, { spec: spec() }],
    ['a k4all that does not know the feature', on, { spec: { components: { 'rook-ceph': { featureGate: 'rook' } } } }],
    ['somebody else looks after a part', on, { spec: spec({ management: 'Unmanaged' }) }],
    ['everything is there', on, { spec: spec(), status: { components: { cloister: done, 'cloister-engine': done } } }],
  ])('none: %s', (_, config, release) => expect(k4allParts('cloister', config, release, true)).toBeNull());

  it('in the order they are installed, before the operator wrote anything', () => {
    expect(parts({})).toEqual([
      { name: 'cloister-engine', state: 'waiting' },
      { name: 'cloister', state: 'waiting' },
    ]);
  });

  it.each([
    [{ state: 'Skipped', message: 'the feature is off' }, { state: 'waiting' }],
    [{ state: 'Pending', message: 'waiting for cert-manager' }, { state: 'waiting', message: 'waiting for cert-manager' }],
    [{ state: 'Installing' }, { state: 'running' }],
    [done, { state: 'done' }],
    [{ state: 'Failed', message: 'no such host' }, { state: 'failed', message: 'no such host' }],
  ])('%j', (status, part) => expect(parts({ 'cloister-engine': status })![0]).toEqual({ name: 'cloister-engine', ...part }));

  it.each([
    ['the first that is not there', {}, ['running', 'waiting']],
    ['the next one', { 'cloister-engine': done }, ['done', 'running']],
    ['not past one that failed', { 'cloister-engine': { state: 'Failed', message: 'no such host' } }, ['failed', 'waiting']],
    ['not one that says what it waits for', { 'cloister-engine': { state: 'Pending', message: 'waiting for cert-manager' } }, ['waiting', 'waiting']],
  ])('once the work has begun, it is at %s', (_, status, states) => expect(parts(status, true)!.map(p => p.state)).toEqual(states));
});
