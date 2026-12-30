import { expiryIn, lifeWords, mediaName, mediaProblems, networkProgress, newMedia, revokeLines, unusable, usbSteps } from './bootmedia';
import { BootMediaSpec, BootMediaStatus } from './types';

const now = Date.parse('2026-01-17T10:00:00Z');
const media = (spec: BootMediaSpec = {}, status?: BootMediaStatus) => ({ ...newMedia('usb', spec), status });

describe('a new media', () => {
  it('lives with the boot server, under a free name', () => {
    expect(newMedia('usb', {}).metadata).toEqual({ name: 'usb', namespace: 'cloister-system' });
    expect(mediaName(now, [])).toBe('media-0117');
    expect(mediaName(now, ['media-0117', 'media-0117-2'])).toBe('media-0117-3');
    expect(expiryIn(4, now)).toBe('2026-01-17T14:00:00Z');
  });
  it.each<[string, BootMediaSpec, string[]]>([
    ['nothing set', {}, []],
    ['an end in the past', { expiresAt: '2026-01-01T00:00:00Z' }, ['expiresAt']],
    ['approval without a person for a day', { autoApprove: true, expiresAt: expiryIn(24, now) }, []],
    ['approval without a person for a week', { autoApprove: true, expiresAt: expiryIn(168, now) }, ['expiresAt']],
    ['approval without a person and no end', { autoApprove: true }, ['expiresAt']],
    ['bad labels, arguments, keys, address', { hostLabels: { 'a b': '' }, kernelArguments: ['a b'], sshAuthorizedKeys: ['x'], network: { address: 'x' } }, ['hostLabels', 'kernelArguments', 'sshAuthorizedKeys', 'network.address']],
  ])('%s', (_n, spec, want) => expect(mediaProblems(media(spec), [], now).map(p => p.field)).toEqual(want));
  it('a name taken or missing', () => {
    expect(mediaProblems(media(), ['usb'], now)[0].text).toMatch(/There is/);
    expect(mediaProblems(newMedia('', {}), [], now)[0].text).toMatch(/Give it a name/);
  });
});

describe('its life', () => {
  it.each<[string, BootMediaSpec, BootMediaStatus | undefined, RegExp | null]>([
    ['ready', {}, { phase: 'Ready', expiresAt: expiryIn(1, now) }, null],
    ['over, before the operator says so', {}, { phase: 'Ready', expiresAt: expiryIn(-1, now) }, /expired/],
    ['revoked', { revoked: true }, { phase: 'Ready' }, /revoked/],
    ['failed', {}, { phase: 'Failed', message: 'no space' }, /no space/],
    ['not started', {}, undefined, /prepared/],
  ])('%s', (_n, spec, status, re) => {
    const r = unusable(media(spec, status), now);
    if (re) expect(r).toMatch(re);
    else expect(r).toBeNull();
  });
  it('in words', () => {
    expect(lifeWords(media({ expiresAt: expiryIn(48, now) }), now)).toBe('2 days left');
    expect(lifeWords(media({ expiresAt: expiryIn(-2, now) }), now)).toBe('expired 2 hours ago');
    expect(lifeWords(media(), now)).toBe('default lifetime');
    expect(revokeLines(media({}, { hosts: 1 }))[1]).toMatch(/1 machine enrolled with it stays as it is/);
  });
});

describe('instructions', () => {
  it('never guess a disk', () => {
    expect(usbSteps('linux', 'usb.iso')[1].code).toMatch(/of=\/dev\/sdX /);
    expect(usbSteps('macos', 'usb.iso')[1].code).toMatch(/rdiskN/);
    expect(usbSteps('windows', 'usb.iso').some(s => s.code)).toBe(false);
  });
});

describe('how far a network start came', () => {
  const at = '2026-01-17T09:58:00Z';
  it.each<[string, BootMediaStatus, RegExp, RegExp]>([
    ['nothing arrived', {}, /No machine has asked/, /look at the DHCP server and the TFTP server/],
    ['iPXE was loaded', { networkStart: { file: 'boot.ipxe', at } }, /asked for boot\.ipxe 2 min/, /look at its screen/],
    ['the live system starts', { networkStart: { file: 'config.ign', at } }, /asked for config\.ign/, /The DHCP server is right.*4 GiB/],
  ])('%s', (_name, status, title, text) => {
    const p = networkProgress(media({}, status), now);
    expect(p.title).toMatch(title);
    expect(p.text).toMatch(text);
  });
});
