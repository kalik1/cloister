/*
 * Physical machines: which disk an installation erases, what a host waits
 * for, what can be done with it now and why not, and which free hosts a
 * pool could take. The rules for the disk are the metal driver's
 * (operator/internal/metal/hoststate/disk.go): the one a person chose;
 * else the smallest empty one of 20 GB or more that is not removable; one
 * with data only when the machine has no other.
 */

import { isIP, parseCidr } from './clusterSpecCidr';
import { bytes, count, ms } from './format';
import { releasedFrom } from './phase';
import { FieldProblem } from './poolSpec';
import { quantity } from './schemaForm';
import { API_GROUP, condition, Host, HostDisk, HostNetwork, HostSpec, NodePool, NodeProvider } from './types';

/** On a Host with a BMC: acted on once, then removed by the controller. */
export const POWER_ANNOTATION = `${API_GROUP}/power`;
export type PowerAction = 'on' | 'off' | 'reset' | 'boot-media';

export const MIN_DISK_BYTES = 20e9;

/* ---------------------------------------------------------------- disks */

export interface DiskChoice {
  disk: HostDisk;
  /** Why it is not taken on its own, or null. */
  reason: string | null;
}

const tooSmall = (d: HostDisk) => (quantity(d.size) ?? 0) < MIN_DISK_BYTES;

/** The order of bytes, as the driver compares: no language rules. */
const before = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

/** Every disk, the one taken without a choice first. */
export function diskChoices(h: Host): DiskChoice[] {
  return (h.status?.inventory?.disks ?? [])
    .map(disk => ({ disk, reason: tooSmall(disk) ? 'Too small: a node needs 20 GB.' : disk.removable ? 'Removable: it may be the USB stick the machine booted from.' : null }))
    .sort(
      (a, b) =>
        Number(!!a.reason) - Number(!!b.reason) ||
        Number(!!a.disk.hasData) - Number(!!b.disk.hasData) ||
        (quantity(a.disk.size) ?? 0) - (quantity(b.disk.size) ?? 0) ||
        // The names sda and sdb can change places at any start: of two equal disks the ID decides.
        before(a.disk.byID ?? '', b.disk.byID ?? '') ||
        before(a.disk.name, b.disk.name)
    );
}

const bare = (s: string) => s.replace(/^\/dev\//, '');
/** The value of spec.installDisk that names a disk for good: its by-id path when it has one. */
export const diskId = (d: HostDisk) => d.byID || `/dev/${bare(d.name)}`;
const bareId = (s: string) => s.replace(/^\/dev\/disk\/by-id\//, '');
export const namesDisk = (d: HostDisk, name: string) => (!!d.byID && bareId(name) === bareId(d.byID)) || bare(name) === bare(d.name);

export interface InstallTarget {
  disk: HostDisk | null;
  /** A person chose it (spec.installDisk). */
  chosen: boolean;
  /** Why the host cannot be installed, or null. */
  problem: string | null;
}

/** The disk an installation of this host erases, as the metal driver picks it. */
export function installTarget(h: Host, wanted = h.spec?.installDisk): InstallTarget {
  const known = !!h.status?.inventory;
  const choices = diskChoices(h);
  if (wanted) {
    const hit = choices.find(c => namesDisk(c.disk, wanted));
    if (!hit) return { disk: null, chosen: true, problem: known ? `The machine has no disk ${wanted}.` : null };
    return { disk: hit.disk, chosen: true, problem: tooSmall(hit.disk) ? hit.reason : null };
  }
  const fit = choices.filter(c => !c.reason).map(c => c.disk);
  if (fit.length > 1 && fit[0].hasData) return { disk: null, chosen: false, problem: `All its ${fit.length} disks hold data. Choose the one to erase.` };
  return { disk: fit[0] ?? null, chosen: false, problem: fit.length || !known ? null : 'No disk of 20 GB or more that is not removable. Add one, or choose a disk by hand.' };
}

/** "Samsung 980 PRO, 931 GiB NVMe". */
export const diskWords = (d: HostDisk) => [d.model, [bytes(quantity(d.size)), d.kind].filter(Boolean).join(' ')].filter(Boolean).join(', ');

/* ------------------------------------------------------------- hardware */

/** "8 CPUs, 32.0 GiB memory, 2 disks". */
export function hardwareWords(h: Host): string {
  const i = h.status?.inventory;
  const parts = [i?.cpus ? count(i.cpus, 'CPU') : '', i?.memory ? `${bytes(quantity(i.memory))} memory` : '', i?.disks?.length ? count(i.disks.length, 'disk') : '', i?.gpus?.length ? count(i.gpus.length, 'GPU') : ''];
  return parts.filter(Boolean).join(', ') || 'Hardware not reported yet';
}

/** "Dell OptiPlex 7060"; "Virtual machine (QEMU)" for a VM. */
export function modelWords(h: Host): string {
  const i = h.status?.inventory;
  const name = [i?.manufacturer, i?.product].filter(Boolean).join(' ');
  return i?.virtual ? `Virtual machine${name ? ` (${name})` : ''}` : name || 'Unknown model';
}

/** The host's first address, for people who look for the machine. */
export const hostAddress = (h: Host): string | undefined => h.status?.inventory?.nics?.flatMap(n => n.addresses ?? []).find(a => isIP(a.split('/')[0]) && !/^(fe80|127\.)/i.test(a));

/** Labels people set (Cloister's own are left out). */
export const ownLabels = (h: Host): Record<string, string> => Object.fromEntries(Object.entries(h.metadata.labels ?? {}).filter(([k]) => !k.startsWith(`${API_GROUP}/`) && k !== 'app.kubernetes.io/managed-by'));

/* ------------------------------------------------------------- timeline */

export interface TimelineStep {
  id: string;
  title: string;
  text: string;
  state: 'done' | 'now' | 'next' | 'problem';
  at?: number | null;
}

/** The step a host is at, by its phase. A joined host is past the last one. */
const PHASE_STEP: Record<string, number> = { Discovered: 1, Available: 2, Claimed: 3, Installing: 3, Rebooting: 4, Joined: 6 };

/** The way of a machine from its first boot to a node, and where it is. */
export function hostTimeline(h: Host): TimelineStep[] {
  const claim = h.status?.claimedBy;
  const installed = condition(h, 'Installed');
  const joined = condition(h, 'Joined');
  const doneAt = (c: typeof installed) => (c?.status === 'True' ? ms(c.lastTransitionTime) : null);
  const steps: Omit<TimelineStep, 'state'>[] = [
    { id: 'booted', title: 'Booted the media', text: h.status?.bootMedia ? `With ${h.status.bootMedia}` : 'The machine told Cloister what it is', at: ms(h.metadata.creationTimestamp) },
    { id: 'approved', title: 'Approved', text: h.spec?.approved ? 'A person, or its boot media, let it in' : 'Nothing is installed or erased before a person says so' },
    { id: 'claimed', title: 'Claimed by a pool', text: claim ? `${claim.cluster} / ${claim.pool}` : 'A pool takes it when it needs a node' },
    { id: 'installed', title: 'Installed', text: h.status?.phase === 'Installing' ? `${h.status.progress ?? 0}% written` : 'The operating system is written to its disk, which is erased', at: doneAt(installed) },
    { id: 'rebooted', title: 'Started from its disk', text: 'It sets itself up and looks for its cluster' },
    { id: 'joined', title: 'Joined', text: claim ? `A node of ${claim.cluster}` : 'A node of its cluster', at: doneAt(joined) },
  ];
  const phase = h.status?.phase ?? '';
  // A phase outside the way (offline, failed, maintenance) keeps the place its facts give it.
  const here = PHASE_STEP[phase] ?? (joined?.status === 'True' ? 6 : installed?.status === 'True' ? 4 : claim ? 3 : h.spec?.approved ? 2 : 1);
  return steps.map((s, i) => ({ ...s, state: i < here ? 'done' : i > here ? 'next' : phase === 'Failed' ? 'problem' : 'now' }));
}

/* -------------------------------------------------------------- actions */

export const waitsForApproval = (h: Host) => !h.spec?.approved && h.status?.phase !== 'Joined';

/** A system on the machine reported within this time: its agent on the media, or a node that still runs. */
const REPORTS = 3 * 60_000;

/**
 * What a person checks before approving again a host that ran a node. Whenever this is asked, Cloister could not
 * prove what the machine started from (with a management controller it starts it itself and no person is asked):
 * the person vouches. Null for a host that never lost an approval.
 */
export function approveAgain(h: Host, now: number): { reports: boolean; keptFor: string; checks: string[] } | null {
  const keptFor = releasedFrom(h);
  if (keptFor === null) return null;
  const reports = now - (ms(h.status?.lastSeen) ?? 0) < REPORTS;
  return {
    reports,
    keptFor,
    checks: [
      reports
        ? 'Something on this machine reports now. Approve it only if you powered it off and started it from a Cloister boot media yourself: an old node that still runs can pose as a machine that was erased.'
        : 'It has not reported for a while. Power it off and start it from a Cloister boot media first, then come back.',
      'The disk of its old node (the one in its record) may be erased when a pool takes it.',
      keptFor ? `It serves ${keptFor} again without anybody. Approving it offers it to every other cluster too.` : 'No cluster gets it before somebody approves it.',
    ],
  };
}

export interface HostReasons {
  approve: string | null;
  release: string | null;
  remove: string | null;
  power: string | null;
}

/** Why each action is not possible now; null when it is. */
export function hostReasons(h: Host): HostReasons {
  const claim = h.status?.claimedBy;
  return {
    // A missing choice of disk is no reason: the approval asks for it.
    approve: h.spec?.approved ? 'The host is approved already.' : !h.status?.inventory ? 'The machine has not told its hardware yet.' : diskChoices(h).some(c => !tooSmall(c.disk)) ? null : installTarget(h).problem,
    release: claim ? null : 'No pool uses this host.',
    remove: claim ? `It is a node of ${claim.cluster}. Release it first.` : null,
    power: h.spec?.bmc ? null : 'Cloister does not know how to reach its management controller (BMC). Add it under Edit.',
  };
}

/** What a person must do at the machine, or null. */
export function byHand(h: Host): string | null {
  switch (h.status?.phase) {
    case 'Releasing':
      return h.spec?.bmc
        ? 'Cloister boots it from its media on its own, erases the disk of the old node and makes it available again.'
        : 'Boot the machine from a Cloister media that is still valid: it erases the disk of the old node and is available again. It has no management controller (BMC), so somebody has to do it.';
    case 'Discovered':
      if (releasedFrom(h) !== null) return 'It ran a node before and was released. The approval says what to check before you let it in again.';
      return 'Look at its hardware and approve it. Nothing is written to its disks before that.';
    case 'Offline':
      return 'Turn it on and check its network cable. A host that is not installed yet must boot the Cloister media.';
    default:
      return null;
  }
}

/* -------------------------------------------------- hosts for a pool */

export interface HostMatch {
  free: Host[];
  /** Hosts that could be free for the pool, and what stands in the way. */
  almost: { host: Host; reason: string }[];
}

const WAITS = 'Waits for approval';

/** The hosts a metal pool of this cluster could take now. */
export function hostsFor(hosts: Host[], cluster: string, parameters: Record<string, unknown> | undefined): HostMatch {
  const want = (parameters?.hostSelector ?? {}) as Record<string, string>;
  const cpus = quantity(parameters?.minCPUs) ?? 0;
  const memory = quantity(parameters?.minMemory) ?? 0;
  const obstacle = (h: Host): string | null => {
    const i = h.status?.inventory;
    const miss = Object.entries(want).find(([k, v]) => h.metadata.labels?.[k] !== v);
    if (miss) return `It has no label ${miss[0]}=${miss[1]}`;
    if (h.spec?.reservedFor && h.spec.reservedFor !== cluster) return `Reserved for ${h.spec.reservedFor}`;
    if ((i?.cpus ?? 0) < cpus) return `It has ${count(i?.cpus ?? 0, 'CPU')}`;
    if ((quantity(i?.memory) ?? 0) < memory) return `It has ${bytes(quantity(i?.memory) ?? 0)} memory`;
    if (h.spec?.maintenance) return 'In maintenance';
    if (!h.spec?.approved) return WAITS;
    if (h.status?.phase !== 'Available') return h.status?.message || `It is ${(h.status?.phase ?? 'not seen yet').toLowerCase()}`;
    return installTarget(h).problem;
  };
  const out: HostMatch = { free: [], almost: [] };
  for (const host of hosts) {
    if (host.status?.claimedBy) continue;
    const reason = obstacle(host);
    if (reason) out.almost.push({ host, reason });
    else out.free.push(host);
  }
  return out;
}

/** Why a metal pool will wait, or null: fewer free hosts than nodes wanted. */
export function hostShortage(hosts: Host[], pool: NodePool, provider: NodeProvider | undefined): string | null {
  if (provider?.spec.driver !== 'metal') return null;
  const missing = (pool.spec.replicas ?? 1) - (pool.status?.replicas ?? 0);
  const m = hostsFor(hosts, pool.spec.clusterName, pool.spec.parameters);
  if (missing <= m.free.length) return null;
  const waiting = m.almost.filter(x => x.reason === WAITS).length;
  return `${count(missing, 'host')} needed, ${m.free.length} free. The pool waits for the others.${waiting ? ` ${count(waiting, 'host waits', 'hosts wait')} for approval.` : ' Boot more machines from a Cloister media.'}`;
}

/* ------------------------------------------------------------- problems */

/** A static address, the same for a host and for a boot media. */
export function networkProblems(n: HostNetwork | undefined, field = 'network'): FieldProblem[] {
  if (!n) return [];
  const out: FieldProblem[] = [];
  const say = (f: string, text: string) => out.push({ field: `${field}.${f}`, text });
  const c = parseCidr(n.address);
  if (!c) say('address', 'An address with its prefix, as 192.0.2.10/24.');
  else if (!c.hostBits && c.prefix < (c.v === 4 ? 31 : 127)) say('address', 'This is the name of the network, not the address of a machine in it.');
  if (n.gateway && !isIP(n.gateway)) say('gateway', 'An IP address.');
  else if (n.gateway && n.gateway === n.address?.split('/')[0]) say('gateway', 'The gateway is another machine than this one.');
  for (const d of n.dns ?? []) if (!isIP(d)) say('dns', `${d} is not an IP address.`);
  if (n.vlan !== undefined && n.vlan !== 0 && !(n.vlan >= 1 && n.vlan <= 4094)) say('vlan', 'From 1 to 4094.');
  return out;
}

export function hostProblems(s: HostSpec | undefined): FieldProblem[] {
  const out = networkProblems(s?.network);
  if (s?.hostname && !/^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/.test(s.hostname)) out.push({ field: 'hostname', text: 'At most 63 lower case letters, digits and "-".' });
  if (s?.bmc) {
    if (!/^https?:\/\/[^\s/]+/.test(s.bmc.address ?? '')) out.push({ field: 'bmc.address', text: 'The Redfish address of the machine, as https://192.0.2.5/redfish/v1/Systems/1.' });
    if (!s.bmc.credentialsSecretName) out.push({ field: 'bmc.credentialsSecretName', text: 'Name the Secret with the user name and password.' });
  }
  return out;
}

/** The hosts that wait for a person, the free ones, those in use and those in trouble: for the top of the list. */
export function hostCounts(hosts: Host[]): { waiting: number; free: number; used: number; trouble: number } {
  const c = { waiting: 0, free: 0, used: 0, trouble: 0 };
  for (const h of hosts) {
    const p = h.status?.phase;
    if (p === 'Failed' || p === 'Offline' || p === 'Releasing') c.trouble++;
    else if (waitsForApproval(h)) c.waiting++;
    else if (h.status?.claimedBy) c.used++;
    else if (p === 'Available') c.free++;
  }
  return c;
}
