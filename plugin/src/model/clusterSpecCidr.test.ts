import { cidrProblem, contains, firstOverlap, freeRange, isIP, nodesOfPodRange, overlaps, parseCidr } from './clusterSpecCidr';

describe('ranges', () => {
  it.each<[string, boolean]>([
    ['10.244.0.0/16', true],
    ['0.0.0.0/0', true],
    ['fd00:10:244::/56', true],
    ['::/0', true],
    ['::ffff:1.2.3.4/128', true],
    ['10.244.0.0', false],
    ['10.244.0/16', false],
    ['10.244.0.0/33', false],
    ['10.256.0.0/16', false],
    ['010.1.0.0/16', false],
    ['fd00::1::/64', false],
    ['1:2:3:4:5:6:7/64', false],
    ['', false],
  ])('%s is a range: %s', (s, ok) => expect(parseCidr(s) !== null).toBe(ok));
  it('names the first address when the host part is set', () => {
    expect(cidrProblem('10.244.3.1/16')).toBe('The range starts at 10.244.0.0/16.');
    expect(cidrProblem('172.20.1.9/30')).toBe('The range starts at 172.20.1.8/30.');
    expect(cidrProblem('fd00::1/64')).toMatch(/first address/);
    expect(cidrProblem('10.0.0.0/8')).toBeNull();
  });
  it.each<[string, string, boolean]>([
    ['10.244.0.0/16', '10.0.0.0/8', true],
    ['10.0.0.0/8', '10.244.0.0/16', true],
    ['10.244.0.0/16', '10.245.0.0/16', false],
    ['10.244.0.0/16', 'fd00::/8', false],
    ['fd00:1::/32', 'fd00:1:2::/48', true],
    ['192.168.1.0/24', '192.168.1.255/32', true],
  ])('%s overlaps %s: %s', (a, b, want) => expect(overlaps(parseCidr(a)!, parseCidr(b)!)).toBe(want));
  it('knows addresses', () => {
    expect([isIP('192.0.2.1'), isIP('fd00::1'), isIP('node.example')]).toEqual([true, true, false]);
    expect([contains(parseCidr('192.0.2.0/24')!, '192.0.2.9'), contains(parseCidr('192.0.2.0/24')!, '192.0.3.9')]).toEqual([true, false]);
  });
  it('counts the nodes a pod range has room for', () => {
    expect([nodesOfPodRange('10.244.0.0/16'), nodesOfPodRange('10.244.0.0/24'), nodesOfPodRange('10.244.0.0/26'), nodesOfPodRange('fd00::/56')]).toEqual([256, 1, 0, null]);
  });
  it('takes the wanted range when it is free, else another', () => {
    expect(freeRange('10.244.0.0/16', ['192.168.0.0/16'])).toBe('10.244.0.0/16');
    expect(freeRange('10.244.0.0/16', ['10.244.0.0/16'])).toBe('10.255.0.0/16');
    expect(freeRange('10.244.0.0/16', ['10.0.0.0/8'])).toBe('172.16.0.0/16');
    expect(firstOverlap('10.244.0.0/16', ['bad', '10.244.9.0/24'])).toBe('10.244.9.0/24');
  });
});
