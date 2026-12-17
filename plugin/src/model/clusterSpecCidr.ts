/*
 * Address ranges: reading them, whether two overlap, and free ones for a
 * new cluster. IPv4 and IPv6, as numbers of 128 bits (IPv4 in the low 32,
 * never compared with IPv6).
 */

export interface Cidr {
  text: string;
  v: 4 | 6;
  /** The first address, as a number. */
  base: bigint;
  prefix: number;
  /** The address given is not the first one of the range ("10.0.0.5/16"). */
  hostBits: boolean;
}

const ONE = BigInt(1);
const bitsOf = (v: 4 | 6) => (v === 4 ? 32 : 128);

function ipv4(s: string): bigint | null {
  const p = s.split('.');
  if (p.length !== 4) return null;
  let n = BigInt(0);
  for (const x of p) {
    if (!/^(0|[1-9]\d{0,2})$/.test(x) || +x > 255) return null;
    n = n * BigInt(256) + BigInt(+x);
  }
  return n;
}

function ipv6(s: string): bigint | null {
  if (!/^[0-9a-fA-F:.]+$/.test(s) || (s.match(/::/g) ?? []).length > 1) return null;
  let text = s;
  const dotted = /^(.*:)(\d+\.\d+\.\d+\.\d+)$/.exec(s);
  if (dotted) {
    const low = ipv4(dotted[2]);
    if (low === null) return null;
    text = `${dotted[1]}${(low >> BigInt(16)).toString(16)}:${(low & BigInt(0xffff)).toString(16)}`;
  }
  const [head, tail] = text.split('::');
  const a = head ? head.split(':') : [];
  const b = tail ? tail.split(':') : [];
  const missing = 8 - a.length - b.length;
  if (text.includes('::') ? missing < 1 : missing !== 0) return null;
  const parts = [...a, ...Array(text.includes('::') ? missing : 0).fill('0'), ...b];
  let n = BigInt(0);
  for (const x of parts) {
    if (!/^[0-9a-fA-F]{1,4}$/.test(x)) return null;
    n = n * BigInt(65536) + BigInt(parseInt(x, 16));
  }
  return n;
}

/** An address as a number and its family, or null. */
export function parseIP(s: string | undefined): { v: 4 | 6; n: bigint } | null {
  const t = (s ?? '').trim();
  const four = ipv4(t);
  if (four !== null) return { v: 4, n: four };
  const six = t.includes(':') ? ipv6(t) : null;
  return six === null ? null : { v: 6, n: six };
}

export const isIP = (s: string | undefined) => parseIP(s) !== null;

export function parseCidr(s: string | undefined): Cidr | null {
  const m = /^([^/]+)\/(\d{1,3})$/.exec((s ?? '').trim());
  const ip = m ? parseIP(m[1]) : null;
  if (!m || !ip) return null;
  const prefix = +m[2];
  const bits = bitsOf(ip.v);
  if (prefix > bits) return null;
  const size = ONE << BigInt(bits - prefix);
  const base = (ip.n / size) * size;
  return { text: m[0], v: ip.v, base, prefix, hostBits: base !== ip.n };
}

const last = (c: Cidr) => c.base + (ONE << BigInt(bitsOf(c.v) - c.prefix)) - ONE;

export const overlaps = (a: Cidr, b: Cidr) => a.v === b.v && a.base <= last(b) && b.base <= last(a);
export const contains = (c: Cidr, ip: string) => {
  const x = parseIP(ip);
  return !!x && x.v === c.v && x.n >= c.base && x.n <= last(c);
};

/** The first address of a range, as text (IPv4; IPv6 keeps what was typed). */
function textOf(v: 4 | 6, base: bigint, prefix: number, typed: string): string {
  if (v === 6) return typed;
  const n = Number(base);
  return `${[24, 16, 8, 0].map(s => Math.floor(n / 2 ** s) % 256).join('.')}/${prefix}`;
}

/** Why a text is not a range, or null. Names the right first address when only the host part is wrong. */
export function cidrProblem(s: string | undefined): string | null {
  const c = parseCidr(s);
  if (!c) return 'Write an address range as 10.244.0.0/16.';
  if (c.hostBits) return c.v === 4 ? `The range starts at ${textOf(4, c.base, c.prefix, c.text)}.` : 'The address has bits set after the prefix: write the first address of the range.';
  return null;
}

/** The first range of `avoid` that overlaps `s`, or null. */
export function firstOverlap(s: string | undefined, avoid: string[]): string | null {
  const c = parseCidr(s);
  if (!c) return null;
  return avoid.find(a => {
    const x = parseCidr(a);
    return !!x && overlaps(c, x);
  }) ?? null;
}

/** How many addresses' worth of /24 a pod range has: one per node. null for IPv6 or an invalid range. */
export function nodesOfPodRange(podCIDR: string | undefined): number | null {
  const c = parseCidr(podCIDR);
  if (!c || c.v === 6) return null;
  return c.prefix > 24 ? 0 : 2 ** (24 - c.prefix);
}

/** The wanted range when it is free, else the first free /16 of 10.0.0.0/8, then of 172.16.0.0/12. */
export function freeRange(wanted: string, avoid: string[]): string {
  if (!firstOverlap(wanted, avoid)) return wanted;
  const tries = [...Array.from({ length: 255 }, (_, i) => `10.${255 - i}.0.0/16`), ...Array.from({ length: 16 }, (_, i) => `172.${16 + i}.0.0/16`)];
  return tries.find(x => !firstOverlap(x, avoid)) ?? wanted;
}
