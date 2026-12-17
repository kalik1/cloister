import { fixtureLists } from './fixtures';
import { search } from './search';

const l = fixtureLists();
const find = (q: string) => search(q, l).map(h => `${h.kind} ${h.name}`);

describe('the search in the top bar', () => {
  it('finds a cluster first, then what is in it', () => {
    const hits = find('demo');
    expect(hits[0]).toBe('cluster demo');
    expect(hits.some(h => h.startsWith('pool '))).toBe(true);
    expect(hits.some(h => h.startsWith('machine '))).toBe(true);
  });

  it('needs every word, in any field, and ignores case', () => {
    expect(find('SANDBOX pods')).toContain('pool pods');
    expect(find('demo nothing-like-this')).toEqual([]);
    expect(find('   ')).toEqual([]);
  });

  it('finds a host by its serial number, and keeps to the limit', () => {
    const h = l.hosts.find(x => x.status?.inventory?.serialNumber)!;
    expect(find(h.status!.inventory!.serialNumber!)).toContain(`host ${h.metadata.name}`);
    expect(search('e', l, 3)).toHaveLength(3);
  });
});
