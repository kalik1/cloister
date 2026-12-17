import type { Lists, ListState } from './context';
import { KeyedLists, listsFor, reportList } from './keyedLists';

const state = (loaded: boolean, n = 0) => ({ loaded, items: Array(n).fill({}), error: null }) as unknown as ListState<any>;
const EMPTY = { clusters: state(false), pools: state(false) } as unknown as Lists;
const start: KeyedLists = { key: 'lab', lists: EMPTY };

describe('lists that follow the Headlamp cluster', () => {
  it('a new cluster starts empty: nothing of the one before shows', () => {
    const lab = reportList(start, 'lab', 'lab', 'clusters', state(true, 2), EMPTY);
    expect(listsFor(lab, 'other', EMPTY)).toBe(EMPTY);
    const other = reportList(lab, 'other', 'other', 'pools', state(true, 1), EMPTY);
    expect(other.lists.clusters.items).toHaveLength(0);
    expect(other.lists.pools.items).toHaveLength(1);
  });

  it('a late answer of the cluster left behind is dropped', () => {
    expect(reportList(start, 'old', 'lab', 'clusters', state(true, 9), EMPTY)).toBe(start);
  });

  it('a list read again keeps what it had until the answer comes', () => {
    const lab = reportList(start, 'lab', 'lab', 'clusters', state(true, 2), EMPTY);
    expect(reportList(lab, 'lab', 'lab', 'clusters', state(false), EMPTY)).toBe(lab);
  });
});
