/*
 * Boot media: the ISO and the network boot entry that turn a machine into
 * a Host. How long one lives, what is risky about it, and the
 * instructions a person follows at the machine.
 */

import { count, ms, relative, spanWords } from './format';
import { networkProblems } from './hosts';
import { FieldProblem, nodeLabelProblem, sshKeyProblem } from './poolSpec';
import { API_VERSION, BootMedia, BootMediaSpec, SYSTEM_NAMESPACE } from './types';

const HOUR = 3_600_000;

export const LIFETIMES: { hours: number; label: string }[] = [
  { hours: 4, label: '4 hours' },
  { hours: 24, label: '1 day' },
  { hours: 168, label: '1 week' },
  { hours: 720, label: '30 days' },
];

/** Above this an approval without a person is refused by the form: the media is as good as a key. */
export const MAX_AUTO_HOURS = 24;

export const expiryIn = (hours: number, now: number) => new Date(now + hours * HOUR).toISOString().replace(/\.\d+Z$/, 'Z');

export function newMedia(name: string, spec: BootMediaSpec): BootMedia {
  return { apiVersion: API_VERSION, kind: 'BootMedia', metadata: { name, namespace: SYSTEM_NAMESPACE }, spec };
}

/** "media-0117", "media-0117-2": a free name of the day. */
export function mediaName(now: number, taken: string[]): string {
  const d = new Date(now);
  const base = `media-${String(d.getMonth() + 1).padStart(2, '0')}${String(d.getDate()).padStart(2, '0')}`;
  let name = base;
  for (let i = 2; taken.includes(name); i++) name = `${base}-${i}`;
  return name;
}

export function mediaProblems(m: BootMedia, taken: string[], now: number): FieldProblem[] {
  const s = m.spec ?? {};
  const out: FieldProblem[] = [];
  const say = (field: string, text: string | null) => text && out.push({ field, text });
  const name = m.metadata.name;
  if (!/^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/.test(name)) say('metadata.name', name ? 'At most 63 lower case letters, digits and "-".' : 'Give it a name.');
  else if (taken.includes(name)) say('metadata.name', `There is a boot media named ${name}.`);
  const end = ms(s.expiresAt);
  if (end !== null && end <= now) say('expiresAt', 'This time is over.');
  if (s.autoApprove && (end === null || end - now > MAX_AUTO_HOURS * HOUR + 60_000)) say('expiresAt', `With automatic approval, at most ${MAX_AUTO_HOURS} hours: whoever has the media gets a machine into your clusters.`);
  for (const [k, v] of Object.entries(s.hostLabels ?? {})) say('hostLabels', nodeLabelProblem(k, v));
  for (const a of s.kernelArguments ?? []) if (/\s/.test(a) || !a) say('kernelArguments', `One argument each, without spaces: "${a}".`);
  for (const k of s.sshAuthorizedKeys ?? []) say('sshAuthorizedKeys', sshKeyProblem(k));
  out.push(...networkProblems(s.network));
  return out;
}

/** Why the media cannot be used to boot a machine now, or null. */
export function unusable(m: BootMedia, now: number): string | null {
  if (m.spec?.revoked) return 'It was revoked.';
  const end = ms(m.status?.expiresAt ?? m.spec?.expiresAt);
  if (end !== null && end <= now) return 'It has expired. Make a new one.';
  switch (m.status?.phase) {
    case 'Ready':
      return null;
    case 'Expired':
      return 'It has expired. Make a new one.';
    case 'Revoked':
      return 'It was revoked.';
    case 'Failed':
      return m.status.message || 'It could not be prepared.';
    default:
      return m.status?.message || 'It is being prepared.';
  }
}

/** When it stops, in words: "6 days left", "expired 2 hours ago". */
export function lifeWords(m: BootMedia, now: number): string {
  if (m.spec?.revoked) return 'revoked';
  const end = ms(m.status?.expiresAt ?? m.spec?.expiresAt);
  if (end === null) return 'default lifetime';
  return end > now ? `${spanWords(end - now)} left` : `expired ${spanWords(now - end)} ago`;
}

/** What revoking it does, in one line each. */
export function revokeLines(m: BootMedia): string[] {
  const n = m.status?.hosts ?? 0;
  return [
    'The ISO, the USB sticks made from it and the network boot entry stop working: no new machine gets in with them.',
    n ? `${count(n, 'machine')} enrolled with it ${n === 1 ? 'stays as it is' : 'stay as they are'}.` : 'No machine enrolled with it.',
    'A machine released from its pool must boot a media that is valid: keep or make one for that.',
  ];
}

/* --------------------------------------------------------- instructions */

export type WriterOS = 'linux' | 'macos' | 'windows';

export interface Instruction {
  text: string;
  /** A command to copy. */
  code?: string;
}

/** How to write the ISO to a USB stick. `/dev/sdX` stays a placeholder on purpose: a guess could erase a disk. */
export function usbSteps(os: WriterOS, file: string): Instruction[] {
  switch (os) {
    case 'linux':
      return [
        { text: 'Put the stick in and find its name: its size and "usb" tell it from your disks.', code: 'lsblk -o NAME,SIZE,TRAN,MODEL' },
        { text: 'Write the ISO to the whole stick (sdX, not sdX1). Everything on it is lost.', code: `sudo dd if=${file} of=/dev/sdX bs=4M conv=fsync oflag=direct status=progress` },
        { text: 'Take the stick out when the command has ended.' },
      ];
    case 'macos':
      return [
        { text: 'Put the stick in and find its name: look for "external, physical".', code: 'diskutil list' },
        { text: 'Release it, then write the ISO to it. Everything on it is lost.', code: `diskutil unmountDisk /dev/diskN && sudo dd if=${file} of=/dev/rdiskN bs=4m` },
        { text: 'If macOS says it cannot read the disk, choose Eject: that is expected.' },
      ];
    default:
      return [
        { text: 'Open Rufus (rufus.ie) or balenaEtcher (etcher.balena.io), choose the ISO and the stick.' },
        { text: 'In Rufus, choose "Write in DD image mode" when it asks. Everything on the stick is lost.' },
        { text: 'Take the stick out safely.' },
      ];
  }
}

/** Files that iPXE and the firmware fetch before the live system. */
const LOADING = ['ipxe-shim.efi', 'ipxe.efi', 'undionly.kpxe', 'cloister.ipxe', 'autoexec.ipxe', 'boot.ipxe'];

/** How far the last network start came, and where to look when the machine is not in the list. */
export function networkProgress(m: BootMedia, now: number): { title: string; text: string } {
  const last = m.status?.networkStart;
  if (!last)
    return {
      title: 'No machine has asked the boot server for a network start yet',
      text: 'If you started one, look at the DHCP server and the TFTP server: the machine got no boot file, the wrong one, or does not reach the boot server.',
    };
  const title = `A machine asked for ${last.file} ${relative(ms(last.at), now)}`;
  return LOADING.includes(last.file)
    ? { title, text: 'The DHCP server sends machines here. This one was on its way to the live system: look at its screen when nothing more comes.' }
    : { title, text: 'The DHCP server is right, and the live system was starting. If the machine is not under Hosts two minutes later, it does not reach the HTTPS port of the boot server, or has less than 4 GiB of memory.' };
}
