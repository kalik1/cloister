import { hostedCluster, nodePool, NOW } from './fixtures';
import { upgradeChange, upgradeChecks, upgradeSteps } from './upgrade';

const patch = { version: 'v1.34.3', kind: 'patch' as const };
const pools = [nodePool('a', 'w'), nodePool('a', 'kept', { kubernetesVersion: 'v1.33.6' }, { version: 'v1.33.6' })];

describe('an upgrade', () => {
  it('with a ready cluster and a fresh snapshot nothing stands in the way', () => {
    expect(upgradeChecks(hostedCluster('a'), pools, patch, NOW).map(c => c.tone)).toEqual(['ok', 'ok', 'ok']);
  });

  it('stops for pools that would be too old, warns without a snapshot and for a new minor', () => {
    const old = nodePool('a', 'old', { kubernetesVersion: 'v1.31.0' }, { version: 'v1.31.0' });
    const c = hostedCluster('a', {}, { etcd: { desired: 1, ready: 1 } });
    const got = upgradeChecks(c, [old], { version: 'v1.35.0', kind: 'minor' }, NOW);
    expect(got.map(x => `${x.tone} ${x.id}`)).toEqual(['ok state', 'err skew', 'warn snapshot', 'warn apis']);
  });

  it('nodes now: only the cluster is written; later: the pools that follow are kept first', () => {
    const c = hostedCluster('a');
    expect(upgradeChange(c, pools, 'v1.34.3', true).pools).toEqual([]);
    const later = upgradeChange(c, pools, 'v1.34.3', false);
    expect(later.after.spec.kubernetesVersion).toBe('v1.34.3');
    expect(later.pools.map(p => [p.after.metadata.name, p.after.spec.kubernetesVersion])).toEqual([['w', 'v1.34.2']]);
    expect(c.spec.kubernetesVersion).toBe('v1.34.2');
  });

  it('tells the order', () => {
    expect(upgradeSteps(hostedCluster('a'), pools, patch, true).map(s => s.title)).toEqual(['The control plane', 'The add-ons', 'The nodes of w', 'kept stays as it is']);
  });
});
