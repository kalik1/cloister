/*
 * Formatting and parsing shared by every view: Go durations ("720h0m0s"), byte sizes, times and ages, counts in words.
 * Every function that depends on the clock takes `now` (ms).
 */

const UNIT_MS: Record<string, number> = {
  ns: 1e-6,
  us: 1e-3,
  µs: 1e-3,
  μs: 1e-3,
  ms: 1,
  s: 1000,
  m: 60_000,
  h: 3_600_000,
};

/** A Go duration ("720h0m0s", "1h30m", "90s", "-1.5h") in ms; null when it is not one. Go's own syntax: no days. */
export function parseGoDuration(s: string | null | undefined): number | null {
  if (s === null || s === undefined) return null;
  const txt = String(s).trim();
  if (txt === '0') return 0;
  const m = /^([-+]?)((?:\d+(?:\.\d*)?|\.\d+)(?:ns|us|µs|μs|ms|s|m|h))+$/.exec(txt);
  if (!m) return null;
  let total = 0;
  for (const part of txt.replace(/^[-+]/, '').matchAll(/(\d+(?:\.\d*)?|\.\d+)(ns|us|µs|μs|ms|s|m|h)/g)) total += parseFloat(part[1]) * UNIT_MS[part[2]];
  return m[1] === '-' ? -total : total;
}

/** ms as a Go duration ("720h0m0s"). Whole seconds. */
export function toGoDuration(ms: number): string {
  const neg = ms < 0;
  let s = Math.round(Math.abs(ms) / 1000);
  const h = Math.floor(s / 3600);
  s -= h * 3600;
  const m = Math.floor(s / 60);
  s -= m * 60;
  const out = h ? `${h}h${m}m${s}s` : m ? `${m}m${s}s` : `${s}s`;
  return neg ? `-${out}` : out;
}

const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

/** A span for people: "30 days", "6 hours", "1 day 12 hours", "45 minutes", "30 seconds". */
export function spanWords(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !isFinite(ms)) return '—';
  const a = Math.abs(ms);
  const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;
  if (a >= DAY) {
    const d = Math.floor(a / DAY);
    const h = Math.round((a - d * DAY) / HOUR);
    return h && d < 7 ? `${plural(d, 'day')} ${plural(h, 'hour')}` : plural(Math.round(a / DAY), 'day');
  }
  if (a >= HOUR) {
    const h = Math.floor(a / HOUR);
    const m = Math.round((a - h * HOUR) / MIN);
    return m && h < 6 ? `${plural(h, 'hour')} ${plural(m, 'minute')}` : plural(Math.round(a / HOUR), 'hour');
  }
  if (a >= MIN) return plural(Math.round(a / MIN), 'minute');
  return plural(Math.round(a / 1000), 'second');
}

/** A short span for tables: "30 d", "6 h", "1 h 5 min", "45 s". */
export function spanShort(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !isFinite(ms)) return '—';
  const a = Math.abs(ms);
  if (a >= 2 * DAY) return `${Math.round(a / DAY)} d`;
  if (a >= DAY) return `${Math.floor(a / DAY)} d ${Math.round((a % DAY) / HOUR)} h`;
  if (a >= HOUR) {
    const h = Math.floor(a / HOUR);
    const m = Math.round((a - h * HOUR) / MIN);
    return m ? `${h} h ${m} min` : `${h} h`;
  }
  if (a >= MIN) return `${Math.round(a / MIN)} min`;
  return `${Math.round(a / 1000)} s`;
}

/** A Go duration in words ("720h0m0s" → "30 days"); the raw text when it does not parse. */
export function goDurationWords(s: string | null | undefined): string {
  const ms = parseGoDuration(s);
  return ms === null ? (s ?? '—') : spanWords(ms);
}

/** "3 min ago", "in 2 h", "just now", relative to now. */
export function relative(at: number | null | undefined, now: number): string {
  if (at === null || at === undefined || !isFinite(at)) return '—';
  const d = at - now;
  if (Math.abs(d) < 30_000) return 'just now';
  const s = spanShort(d);
  return d < 0 ? `${s} ago` : `in ${s}`;
}

/** Milliseconds of an RFC 3339 time; null when absent or invalid. */
export function ms(t: string | number | null | undefined): number | null {
  if (t === null || t === undefined || t === '') return null;
  const v = typeof t === 'number' ? t : Date.parse(t);
  return isFinite(v) ? v : null;
}

/** A date and time for people, in the browser's zone: "14 Dec 02:00". With the year when not this year. */
export function dateTime(at: number | null | undefined, now: number): string {
  if (at === null || at === undefined || !isFinite(at)) return '—';
  const d = new Date(at);
  const sameYear = d.getFullYear() === new Date(now).getFullYear();
  const day = d.toLocaleDateString(undefined, { day: 'numeric', month: 'short', ...(sameYear ? {} : { year: 'numeric' }) });
  const time = d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
  return `${day} ${time}`;
}

const BYTE_UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];

/** Bytes in binary units: "1.5 GiB". */
export function bytes(n: number | null | undefined): string {
  if (n === null || n === undefined || !isFinite(n)) return '—';
  let v = Math.abs(n);
  let i = 0;
  while (v >= 1024 && i < BYTE_UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  const txt = i === 0 ? String(Math.round(v)) : v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2);
  return `${n < 0 ? '-' : ''}${txt} ${BYTE_UNITS[i]}`;
}

/** A Kubernetes quantity ("10Gi", "500M", "1.5Ti") in bytes; null when it is not one. */
export function parseQuantity(q: string | number | null | undefined): number | null {
  if (q === null || q === undefined) return null;
  if (typeof q === 'number') return q;
  const m = /^([0-9.]+)([KMGTPE]i?|[mkMGTPE])?$/.exec(q.trim());
  if (!m) return null;
  const v = parseFloat(m[1]);
  const u = m[2] ?? '';
  const bin: Record<string, number> = { Ki: 2 ** 10, Mi: 2 ** 20, Gi: 2 ** 30, Ti: 2 ** 40, Pi: 2 ** 50, Ei: 2 ** 60 };
  const dec: Record<string, number> = { m: 1e-3, k: 1e3, K: 1e3, M: 1e6, G: 1e9, T: 1e12, P: 1e15, E: 1e18 };
  return v * (bin[u] ?? dec[u] ?? 1);
}

/** "1 node", "3 nodes"; `many` for irregular plurals. */
export function count(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** "a, b and c". */
export function listWords(items: string[], last = 'and'): string {
  if (items.length <= 1) return items[0] ?? '';
  return `${items.slice(0, -1).join(', ')} ${last} ${items[items.length - 1]}`;
}

/** A percentage 0..100 of done/total, or null when the total is unknown. */
export function percent(done: number | null | undefined, total: number | null | undefined): number | null {
  if (!total || total <= 0 || done === null || done === undefined) return null;
  return Math.max(0, Math.min(100, (done / total) * 100));
}

/** "succeeded" → "Succeeded": a word as the screens write states. */
export function upperFirst(s: string): string {
  return s ? s[0].toUpperCase() + s.slice(1) : s;
}

/** The first letter in lower case, the rest as is ("Being built" to "being built"). */
export function lowerFirst(s: string): string {
  return s ? s[0].toLowerCase() + s.slice(1) : s;
}

/** A long message cut to `max` characters with "…" (the screens give the whole of it as a title). */
export function clip(text: string | null | undefined, max: number): string {
  const s = text ?? '';
  return s.length <= max ? s : `${s.slice(0, max - 1).trimEnd()}…`;
}
