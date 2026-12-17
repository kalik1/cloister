import { cond, CONFIG, hostedCluster, machine, nodePool, PROVIDERS } from './fixtures';
import { groupCells, planOf, ring, spaced } from './plan';

const ctx = { providers: PROVIDERS, platform: CONFIG.status!.platform };

describe('the plan of a cluster', () => {
  it('draws its wall by the weakest pool, its gate by the endpoint, a cell per machine', () => {
    const p = planOf(hostedCluster('demo'), [nodePool('demo', 'workers')], ctx);
    expect([p.level, p.breached, p.open, p.court, p.cells.length, p.per]).toEqual(['VirtualMachine', false, true, 'ok', 3, 1]);
    expect(p.label).toBe('Plan of demo: the wall is virtual machines, its control plane has 1 of 1 replicas ready, 3 of 3 nodes ready and the API server answers.');
  });

  it('breaks the wall when nothing enforces it, or policies are off', () => {
    const off = hostedCluster('a', { isolation: { networkPolicies: false } });
    expect(planOf(off, [], ctx).breached).toBe(true);
    expect(planOf(hostedCluster('a'), [], { ...ctx, platform: { ...ctx.platform, networkPolicyEngine: '' } }).breached).toBe(true);
    expect(planOf(hostedCluster('a', {}, { conditions: [] }), [], { providers: [] }).breached).toBeNull();
  });

  it('shows wanted nodes as empty cells, and a control plane that is down whatever the nodes do', () => {
    const pool = nodePool('demo', 'workers', { replicas: 4 }, { machines: [machine('a'), machine('b', { ready: false })] });
    const p = planOf(hostedCluster('demo', {}, { phase: 'Degraded', conditions: [cond('ControlPlaneReady', 'False'), cond('EndpointReady', 'False')] }), [pool], ctx);
    expect(p.cells.map(c => [c.tone, !!c.wanted])).toEqual([['ok', false], ['warn', false], ['idle', true], ['idle', true]]);
    expect([p.court, p.open]).toEqual(['err', false]);
  });

  it('counts nodes from the status when the pools cannot be read', () => {
    expect(planOf(hostedCluster('demo', {}, { nodes: { desired: 3, ready: 2 } }), [], ctx).cells.map(c => c.tone)).toEqual(['ok', 'ok', 'warn']);
  });
});

describe('many nodes', () => {
  it('stand several to a cell, and a broken one still shows', () => {
    const cells = Array.from({ length: 500 }, (_x, i) => ({ key: `${i}`, pool: i < 490 ? 'a' : 'b', tone: i === 77 ? ('err' as const) : ('ok' as const), title: '' }));
    const g = groupCells(cells);
    expect(g.cells.length).toBeLessThanOrEqual(60);
    expect(g.per).toBeGreaterThan(8);
    expect(g.cells.filter(c => c.tone === 'err').length).toBe(1);
    expect(g.cells.filter(c => c.pool === 'b').length).toBeGreaterThan(0);
  });
});

describe('places on the ring', () => {
  it.each([0, 1, 3, 15, 16, 40, 75])('%i cells: distinct places, none on the gate', n => {
    const { side, slots } = ring(n);
    expect(slots.length).toBe(n);
    expect(new Set(slots.map(s => `${s.x},${s.y}`)).size).toBe(n);
    expect(slots.some(s => s.y === side - 1 && s.x === (side - 1) / 2)).toBe(false);
    expect(slots.every(s => s.x === 0 || s.y === 0 || s.x === side - 1 || s.y === side - 1)).toBe(true);
  });

  it('puts an odd number around the top middle, and a gap between pools', () => {
    expect(ring(1).slots).toEqual([{ x: 2, y: 0 }]);
    expect(spaced([{ pool: 'a' }, { pool: 'a' }, { pool: 'b' }] as any).map(c => c?.pool ?? null)).toEqual(['a', 'a', null, 'b']);
  });
});
