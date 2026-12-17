import { byHand, diskChoices, diskId, hardwareWords, hostAddress, hostCounts, hostProblems, hostReasons, hostsFor, hostShortage, hostTimeline, installTarget, modelWords, networkProblems, ownLabels } from './hosts';
import { Host, HostDisk, HostSpec, HostStatus, NodePool, NodeProvider } from './types';

const ssd: HostDisk = { name: 'sda', byID: '/dev/disk/by-id/ata-ssd', size: '500G', kind: 'SSD', model: 'Samsung', hasData: true };
const nvme: HostDisk = { name: 'nvme0n1', size: '1T', kind: 'NVMe' };
const stick: HostDisk = { name: 'sdb', size: '64G', removable: true };
const small: HostDisk = { name: 'sdc', size: '8G' };
const host = (spec: HostSpec = {}, status: HostStatus = {}, name = 'h1'): Host => ({
  metadata: { name, labels: { rack: 'a', 'cloister.magesgate.com/cluster': 'x' } },
  spec,
  status: { phase: 'Available', inventory: { cpus: 8, memory: '32Gi', disks: [nvme, stick, small, ssd] }, ...status },
});

describe('the disk to erase', () => {
  const disks = (...d: HostDisk[]) => installTarget(host({}, { inventory: { disks: d } }));
  const empty = (name: string, o: Partial<HostDisk> = {}): HostDisk => ({ name, size: '500G', ...o });
  it.each<[string, HostDisk[], string | undefined]>([
    ['an empty one before a smaller one with data', [ssd, nvme], 'nvme0n1'],
    ['the smallest of the empty ones', [empty('sdx', { size: '2T' }), empty('sdy')], 'sdy'],
    ['of two equal ones the lower ID, whatever their names', [empty('sda', { byID: '/dev/disk/by-id/b' }), empty('sdb', { byID: '/dev/disk/by-id/a' })], 'sdb'],
    ['of two equal ones without an ID the lower name', [empty('sdb'), empty('sda')], 'sda'],
    ['the one with data when there is no other', [ssd, stick, small], 'sda'],
    ['none when several hold data', [ssd, empty('sdz', { hasData: true })], undefined],
  ])('is %s', (_what, d, name) => expect(disks(...d).disk?.name).toBe(name));
  it('asks for a choice when several hold data, and the approval is where it is made', () => {
    const h = host({}, { inventory: { disks: [ssd, empty('sdz', { hasData: true })] } });
    expect(installTarget(h).problem).toMatch(/All its 2 disks hold data/);
    expect(hostReasons(h).approve).toBeNull();
    expect(installTarget(h, 'sdz')).toMatchObject({ chosen: true, problem: null });
  });
  it('lists the disks with the one it takes first', () => {
    expect(installTarget(host())).toEqual({ disk: nvme, chosen: false, problem: null });
    expect(diskChoices(host()).map(c => [c.disk.name, !!c.reason])).toEqual([
      ['nvme0n1', false],
      ['sda', false],
      ['sdc', true],
      ['sdb', true],
    ]);
  });
  it.each(['/dev/disk/by-id/ata-ssd', 'ata-ssd', '/dev/sda', 'sda'])('is the one a person names: %s', n => expect(installTarget(host({ installDisk: n }))).toMatchObject({ disk: ssd, chosen: true, problem: null }));
  it('says what is wrong with it', () => {
    expect(installTarget(host({ installDisk: 'sdz' })).problem).toMatch(/no disk sdz/);
    expect(installTarget(host({ installDisk: 'sdc' })).problem).toMatch(/Too small/);
    expect(installTarget(host({}, { inventory: { disks: [stick, small] } })).problem).toMatch(/No disk/);
    expect(installTarget({ metadata: { name: 'new' } })).toEqual({ disk: null, chosen: false, problem: null });
  });
  it('is named by its id, which a new cable order does not change', () => expect([diskId(ssd), diskId(nvme)]).toEqual(['/dev/disk/by-id/ata-ssd', '/dev/nvme0n1']));
});

describe('hardware in words', () => {
  it('sums it up', () => {
    expect(hardwareWords(host())).toBe('8 CPUs, 32.0 GiB memory, 4 disks');
    expect(hardwareWords({ metadata: { name: 'x' } })).toMatch(/not reported/);
    expect(modelWords(host({}, { inventory: { virtual: true, manufacturer: 'QEMU' } }))).toBe('Virtual machine (QEMU)');
    expect(ownLabels(host())).toEqual({ rack: 'a' });
    expect(hostAddress(host({}, { inventory: { nics: [{ name: 'a', mac: 'm', addresses: ['fe80::1/64', '192.0.2.9/24'] }] } }))).toBe('192.0.2.9/24');
  });
});

describe('the way to a node', () => {
  const states = (h: Host) =>
    hostTimeline(h)
      .map(s => s.state)
      .join(' ');
  it.each<[string, Host, string]>([
    ['found', host({}, { phase: 'Discovered' }), 'done now next next next next'],
    ['free', host({ approved: true }), 'done done now next next next'],
    ['installing', host({ approved: true }, { phase: 'Installing', progress: 40 }), 'done done done now next next'],
    ['joined', host({ approved: true }, { phase: 'Joined' }), 'done done done done done done'],
    ['failed while installing', host({ approved: true }, { phase: 'Failed', claimedBy: { cluster: 'c', pool: 'p', namespace: 'n', machine: 'm' } }), 'done done done problem next next'],
    ['offline after it joined', host({ approved: true }, { phase: 'Offline', conditions: [{ type: 'Joined', status: 'True' }] }), 'done done done done done done'],
  ])('%s', (_n, h, want) => expect(states(h)).toBe(want));
  it('shows the progress', () => expect(hostTimeline(host({ approved: true }, { phase: 'Installing', progress: 40 }))[3].text).toBe('40% written'));
});

describe('what can be done now', () => {
  const claimedBy = { cluster: 'demo', pool: 'metal', namespace: 'cloister-demo', machine: 'm' };
  it('a node is released before it is deleted', () => {
    expect(hostReasons(host({ approved: true }, { claimedBy }))).toMatchObject({ release: null, remove: expect.stringMatching(/Release it first/), power: expect.stringMatching(/BMC/) });
    expect(hostReasons(host())).toMatchObject({ approve: null, release: expect.stringMatching(/No pool/), remove: null });
  });
  it('a host without hardware or disk is not approved', () => {
    expect(hostReasons({ metadata: { name: 'x' } }).approve).toMatch(/hardware/);
    expect(hostReasons(host({}, { inventory: { disks: [small] } })).approve).toMatch(/No disk/);
  });
  it('says who has to do what by hand', () => {
    expect(byHand(host({}, { phase: 'Releasing' }))).toMatch(/somebody has to/);
    expect(byHand(host({ bmc: { address: 'https://b', credentialsSecretName: 's' } }, { phase: 'Releasing' }))).toMatch(/on its own/);
    expect(byHand(host())).toBeNull();
  });
  it('counts', () => {
    expect(hostCounts([host({ approved: true }), host({}, { phase: 'Discovered' }), host({ approved: true }, { claimedBy, phase: 'Joined' }), host({}, { phase: 'Offline' })])).toEqual({ waiting: 1, free: 1, used: 1, trouble: 1 });
  });
});

describe('hosts for a pool', () => {
  const hosts = [
    host({ approved: true }, {}, 'free'),
    host({}, { phase: 'Discovered' }, 'waits'),
    host({ approved: true, reservedFor: 'other' }, {}, 'kept'),
    host({ approved: true, maintenance: true }, {}, 'repair'),
    host({ approved: true }, { inventory: { cpus: 2, memory: '4Gi', disks: [ssd] } }, 'tiny'),
  ];
  it('takes only what fits, and says why for the rest', () => {
    const m = hostsFor(hosts, 'demo', { hostSelector: { rack: 'a' }, minCPUs: 4 });
    expect(m.free.map(h => h.metadata.name)).toEqual(['free']);
    expect(Object.fromEntries(m.almost.map(x => [x.host.metadata.name, x.reason]))).toEqual({ waits: 'Waits for approval', kept: 'Reserved for other', repair: 'In maintenance', tiny: 'It has 2 CPUs' });
    expect(hostsFor(hosts, 'demo', { hostSelector: { rack: 'b' } }).free).toEqual([]);
  });
  it('says when a pool will wait', () => {
    const pool = (replicas: number): NodePool => ({ metadata: { name: 'p' }, spec: { clusterName: 'demo', provider: 'metal', replicas, parameters: { minCPUs: 4 } } });
    const metal = { metadata: { name: 'metal' }, spec: { driver: 'metal' } } as NodeProvider;
    expect(hostShortage(hosts, pool(1), metal)).toBeNull();
    expect(hostShortage(hosts, pool(3), metal)).toMatch(/3 hosts needed, 1 free.*1 host waits for approval/);
    expect(hostShortage(hosts, pool(3), undefined)).toBeNull();
  });
});

describe('problems', () => {
  it.each<[string, string | undefined]>([
    ['192.0.2.10/24', undefined],
    ['192.0.2.0/24', 'network.address'],
    ['192.0.2.10', 'network.address'],
    ['192.0.2.0/31', undefined],
  ])('address %s', (address, field) => expect(networkProblems({ address })[0]?.field).toBe(field));
  it('finds the rest', () => {
    expect(networkProblems({ address: '192.0.2.10/24', gateway: '192.0.2.10', dns: ['x'], vlan: 5000 }).map(p => p.field)).toEqual(['network.gateway', 'network.dns', 'network.vlan']);
    expect(hostProblems({ hostname: 'A', bmc: { address: 'x', credentialsSecretName: '' } }).map(p => p.field)).toEqual(['hostname', 'bmc.address', 'bmc.credentialsSecretName']);
    expect(hostProblems(undefined)).toEqual([]);
  });
});
