import { hostedCluster, nodePool } from './fixtures';
import { compareVersions, laterVersions, minorOf, poolSkews, proposedTarget, upgradeTargets } from './version';

const OFFERED = ['v1.36.0', 'v1.35.1', 'v1.34.3', 'v1.34.2', 'v1.33.6'];

describe('versions to upgrade to', () => {
  it('are newer patches and the next minor, newest first; never older, never two minors ahead', () => {
    expect(upgradeTargets('v1.34.2', OFFERED)).toEqual([
      { version: 'v1.35.1', kind: 'minor' },
      { version: 'v1.34.3', kind: 'patch' },
    ]);
    expect(laterVersions('v1.34.2', OFFERED)).toEqual(['v1.36.0']);
    expect(upgradeTargets('v1.36.0', OFFERED)).toEqual([]);
    expect(upgradeTargets('what', OFFERED)).toEqual([]);
  });

  it('the fixes are proposed before a new minor', () => {
    expect(proposedTarget(upgradeTargets('v1.34.2', OFFERED))?.version).toBe('v1.34.3');
    expect(proposedTarget(upgradeTargets('v1.34.3', OFFERED))?.version).toBe('v1.35.1');
  });

  it('compare as numbers', () => {
    expect(['v1.9.0', 'v1.34.10', 'v1.34.9'].sort(compareVersions)).toEqual(['v1.9.0', 'v1.34.9', 'v1.34.10']);
    expect(minorOf('v1.34.2')).toBe('v1.34');
  });

  it('a pool more than three minors behind blocks', () => {
    const c = hostedCluster('demo');
    const old = nodePool('demo', 'old', { kubernetesVersion: 'v1.31.0' }, { version: 'v1.31.0' });
    expect(poolSkews([old], c, 'v1.34.3')[0]).toMatchObject({ minorsBehind: 3, blocks: false, follows: false });
    expect(poolSkews([old], c, 'v1.35.1')[0]).toMatchObject({ minorsBehind: 4, blocks: true });
  });
});
