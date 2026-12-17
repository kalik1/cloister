/*
 * The plan of etcd snapshots: cron's fields parsed as Kubernetes' CronJob
 * controller does (robfig/cron v3's ParseStandard and Next), the words for
 * people, and the next runs.
 *
 * - Five fields: minute (0-59), hour (0-23), day of month (1-31), month
 *   (1-12 or jan-dec), day of week (0-6 or sun-sat; 7 is refused); lists
 *   (1,5), ranges (1-5), steps (*\/15, 5/10 = 5-max/10), "*" and "?".
 * - Descriptors: @yearly @annually @monthly @weekly @daily @midnight
 *   @hourly and "@every <Go duration>".
 * - An optional "CRON_TZ=<zone> " or "TZ=<zone> " prefix. Without it the
 *   operator's CronJob runs in UTC.
 * - Day of month and day of week: when either is "*" (or "?"), both must
 *   match; when both are restricted, either may.
 */

import { parseGoDuration } from './format';

export type Cron =
  | {
      kind: 'spec';
      minute: boolean[];
      hour: boolean[];
      dom: boolean[];
      month: boolean[];
      dow: boolean[];
      domStar: boolean;
      dowStar: boolean;
      tz: string;
      text: string;
    }
  | { kind: 'every'; delayMs: number; tz: string; text: string };

export type CronParse = { ok: true; cron: Cron; error?: undefined } | { ok: false; error: string; cron?: undefined };

interface Bounds {
  min: number;
  max: number;
  names?: Record<string, number>;
}

const MINUTE: Bounds = { min: 0, max: 59 };
const HOUR: Bounds = { min: 0, max: 23 };
const DOM: Bounds = { min: 1, max: 31 };
const MONTH: Bounds = {
  min: 1,
  max: 12,
  names: { jan: 1, feb: 2, mar: 3, apr: 4, may: 5, jun: 6, jul: 7, aug: 8, sep: 9, oct: 10, nov: 11, dec: 12 },
};
const DOW: Bounds = { min: 0, max: 6, names: { sun: 0, mon: 1, tue: 2, wed: 3, thu: 4, fri: 5, sat: 6 } };

const DESCRIPTORS: Record<string, string> = {
  '@yearly': '0 0 1 1 *',
  '@annually': '0 0 1 1 *',
  '@monthly': '0 0 1 * *',
  '@weekly': '0 0 * * 0',
  '@daily': '0 0 * * *',
  '@midnight': '0 0 * * *',
  '@hourly': '0 * * * *',
};

class CronError extends Error {}

function mustParseInt(expr: string): number {
  if (!/^[-+]?\d+$/.test(expr)) throw new CronError(`failed to parse int from ${expr}`);
  const n = parseInt(expr, 10);
  if (n < 0) throw new CronError(`negative number (${n}) not allowed: ${expr}`);
  return n;
}

function parseIntOrName(expr: string, b: Bounds): number {
  const named = b.names?.[expr.toLowerCase()];
  return named !== undefined ? named : mustParseInt(expr);
}

/** One range of a field: sets its values in `bits`; true when it is a star (no step above 1). */
function getRange(expr: string, b: Bounds, bits: boolean[]): boolean {
  const rangeAndStep = expr.split('/');
  const lowAndHigh = rangeAndStep[0].split('-');
  const singleDigit = lowAndHigh.length === 1;
  let start: number;
  let end: number;
  let star = false;
  if (lowAndHigh[0] === '*' || lowAndHigh[0] === '?') {
    start = b.min;
    end = b.max;
    star = true;
  } else {
    start = parseIntOrName(lowAndHigh[0], b);
    if (lowAndHigh.length === 1) end = start;
    else if (lowAndHigh.length === 2) end = parseIntOrName(lowAndHigh[1], b);
    else throw new CronError(`too many hyphens: ${expr}`);
  }
  let step: number;
  if (rangeAndStep.length === 1) step = 1;
  else if (rangeAndStep.length === 2) {
    step = mustParseInt(rangeAndStep[1]);
    // "N/step" means "N-max/step".
    if (singleDigit) end = b.max;
    if (step > 1) star = false;
  } else throw new CronError(`too many slashes: ${expr}`);
  if (start < b.min) throw new CronError(`beginning of range (${start}) below minimum (${b.min}): ${expr}`);
  if (end > b.max) throw new CronError(`end of range (${end}) above maximum (${b.max}): ${expr}`);
  if (start > end) throw new CronError(`beginning of range (${start}) beyond end of range (${end}): ${expr}`);
  if (step === 0) throw new CronError(`step of range should be a positive number: ${expr}`);
  for (let i = start; i <= end; i += step) bits[i] = true;
  return star;
}

function getField(field: string, b: Bounds): { bits: boolean[]; star: boolean } {
  const bits = new Array(b.max + 1).fill(false);
  let star = false;
  for (const expr of field.split(',')) star = getRange(expr, b, bits) || star;
  return { bits, star };
}

function validZone(tz: string): boolean {
  if (tz === 'UTC' || tz === 'Local') return true;
  try {
    new Intl.DateTimeFormat('en-US', { timeZone: tz });
    return true;
  } catch {
    return false;
  }
}

/** Parses a schedule as robfig/cron v3's ParseStandard does. */
export function parseCron(input: string | null | undefined): CronParse {
  let spec = (input ?? '').trim();
  if (!spec) return { ok: false, error: 'Schedule must be a non-empty valid Cron expression' };
  let tz = 'UTC';
  try {
    if (spec.startsWith('TZ=') || spec.startsWith('CRON_TZ=')) {
      const eq = spec.indexOf('=');
      const sp = spec.search(/\s/);
      if (sp < 0) throw new CronError(`provided bad location ${spec.slice(eq + 1)}: missing schedule after the time zone`);
      tz = spec.slice(eq + 1, sp);
      if (!validZone(tz)) throw new CronError(`provided bad location ${tz}: unknown time zone`);
      if (tz === 'Local') tz = 'UTC';
      spec = spec.slice(sp).trim();
    }
    if (spec.startsWith('@')) {
      if (spec.startsWith('@every ')) {
        const d = parseGoDuration(spec.slice('@every '.length).trim());
        if (d === null || d < 0) throw new CronError(`failed to parse duration ${spec}`);
        const delay = Math.max(1000, Math.floor(d / 1000) * 1000);
        return { ok: true, cron: { kind: 'every', delayMs: delay, tz, text: input!.trim() } };
      }
      const equiv = DESCRIPTORS[spec];
      if (!equiv) throw new CronError(`unrecognized descriptor: ${spec}`);
      spec = equiv;
    }
    const fields = spec.split(/\s+/).filter(Boolean);
    if (fields.length !== 5) throw new CronError(`expected exactly 5 fields, found ${fields.length}: [${fields.join(' ')}]`);
    const minute = getField(fields[0], MINUTE);
    const hour = getField(fields[1], HOUR);
    const dom = getField(fields[2], DOM);
    const month = getField(fields[3], MONTH);
    const dow = getField(fields[4], DOW);
    return {
      ok: true,
      cron: {
        kind: 'spec',
        minute: minute.bits,
        hour: hour.bits,
        dom: dom.bits,
        month: month.bits,
        dow: dow.bits,
        domStar: dom.star,
        dowStar: dow.star,
        tz,
        text: input!.trim(),
      },
    };
  } catch (e) {
    return { ok: false, error: `invalid schedule: ${(e as Error).message}` };
  }
}

/* ------------------------------------------------------- wall clock in tz */

const fmtCache = new Map<string, Intl.DateTimeFormat>();

/** The instant's wall clock in `tz`, as epoch ms whose UTC fields are that wall clock. */
export function toWall(instant: number, tz: string): number {
  if (tz === 'UTC') return instant;
  let f = fmtCache.get(tz);
  if (!f) {
    f = new Intl.DateTimeFormat('en-US', { timeZone: tz, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric' });
    fmtCache.set(tz, f);
  }
  const p: Record<string, number> = {};
  for (const part of f.formatToParts(new Date(instant))) if (part.type !== 'literal') p[part.type] = Number(part.value);
  return Date.UTC(p.year, p.month - 1, p.day, p.hour % 24, p.minute, p.second) + (instant % 1000);
}

/** The instant of a wall clock in `tz` (the earlier one in a DST overlap, approximately). */
export function fromWall(wall: number, tz: string): number {
  if (tz === 'UTC') return wall;
  const off1 = toWall(wall, tz) - wall;
  const guess = wall - off1;
  const off2 = toWall(guess, tz) - guess;
  return wall - off2;
}

/* ------------------------------------------------------------------- next */

function dayMatches(c: Extract<Cron, { kind: 'spec' }>, d: Date): boolean {
  const domMatch = c.dom[d.getUTCDate()];
  const dowMatch = c.dow[d.getUTCDay()];
  if (c.domStar || c.dowStar) return domMatch && dowMatch;
  return domMatch || dowMatch;
}

/** The first run strictly after `after` (ms), or null when none within five years. */
export function nextAfter(c: Cron, after: number): number | null {
  if (c.kind === 'every') return Math.floor(after / 1000) * 1000 + c.delayMs;
  // Work on the wall clock of the zone, with UTC arithmetic.
  let t = toWall(after, c.tz);
  t = Math.floor(t / 1000) * 1000 + 1000; // the upcoming second
  let d = new Date(t);
  const yearLimit = d.getUTCFullYear() + 5;
  let added = false;
  for (;;) {
    if (d.getUTCFullYear() > yearLimit) return null;
    let wrapped = false;
    while (!c.month[d.getUTCMonth() + 1]) {
      if (!added) {
        added = true;
        d = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1));
      }
      d = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 1));
      if (d.getUTCMonth() === 0) {
        wrapped = true;
        break;
      }
    }
    if (wrapped) continue;
    while (!dayMatches(c, d)) {
      if (!added) {
        added = true;
        d = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()));
      }
      d = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate() + 1));
      if (d.getUTCDate() === 1) {
        wrapped = true;
        break;
      }
    }
    if (wrapped) continue;
    while (!c.hour[d.getUTCHours()]) {
      if (!added) {
        added = true;
        d = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate(), d.getUTCHours()));
      }
      d = new Date(d.getTime() + 3_600_000);
      if (d.getUTCHours() === 0) {
        wrapped = true;
        break;
      }
    }
    if (wrapped) continue;
    while (!c.minute[d.getUTCMinutes()]) {
      if (!added) {
        added = true;
        d = new Date(Math.floor(d.getTime() / 60_000) * 60_000);
      }
      d = new Date(d.getTime() + 60_000);
      if (d.getUTCMinutes() === 0) {
        wrapped = true;
        break;
      }
    }
    if (wrapped) continue;
    // Standard specs run at second 0.
    if (d.getUTCSeconds() !== 0) {
      if (!added) added = true;
      d = new Date(Math.floor(d.getTime() / 60_000) * 60_000 + 60_000);
      continue;
    }
    return fromWall(d.getTime(), c.tz);
  }
}

/** The runs after `after`, at most `limit`, up to `until` when given. */
export function runsAfter(c: Cron, after: number, limit: number, until?: number): number[] {
  const out: number[] = [];
  let t = after;
  while (out.length < limit) {
    const n = nextAfter(c, t);
    if (n === null || (until !== undefined && n > until)) break;
    out.push(n);
    t = n;
  }
  return out;
}

/* ------------------------------------------------------------------ words */

const DAY_NAMES = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const MONTH_NAMES = ['', 'January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];

const on = (bits: boolean[], from = 0) => bits.map((v, i) => (v && i >= from ? i : -1)).filter(i => i >= 0);
const all = (bits: boolean[], from = 0) => on(bits, from).length === bits.length - from;
const pad = (n: number) => String(n).padStart(2, '0');

/** A regular step over a full field (0, 15, 30, 45 → 15), or 0. */
function stepOf(values: number[], min: number, max: number): number {
  if (values.length < 2 || values[0] !== min) return 0;
  const s = values[1] - values[0];
  for (let i = 1; i < values.length; i++) if (values[i] - values[i - 1] !== s) return 0;
  return values[values.length - 1] + s > max ? s : 0;
}

/** The schedule in plain words: "every day at 02:00 (UTC)", "every 15 minutes", "every 6 hours, counted from the last run". */
export function cronWords(c: Cron): string {
  const zone = c.tz === 'UTC' ? ' (UTC)' : ` (${c.tz})`;
  if (c.kind === 'every') {
    const ms = c.delayMs;
    const unit =
      ms % 86_400_000 === 0
        ? [ms / 86_400_000, 'day']
        : ms % 3_600_000 === 0
        ? [ms / 3_600_000, 'hour']
        : ms % 60_000 === 0
        ? [ms / 60_000, 'minute']
        : [ms / 1000, 'second'];
    const [n, w] = unit as [number, string];
    return `every ${n === 1 ? w : `${n} ${w}s`}, counted from the last run`;
  }
  const mins = on(c.minute);
  const hours = on(c.hour);
  const allDays = all(c.dom, 1) && all(c.dow) && all(c.month, 1);
  // Every N minutes / every minute.
  if (all(c.hour) && allDays) {
    if (mins.length === 60) return 'every minute';
    const s = stepOf(mins, 0, 59);
    if (s) return `every ${s} minutes`;
    if (mins.length === 1) return mins[0] === 0 ? 'every hour, on the hour' : `every hour at ${mins[0]} minutes past`;
  }
  const s = stepOf(hours, 0, 23);
  if (allDays && mins.length === 1 && s) return `every ${s} hours at ${pad(mins[0])} past${zone}`;
  const times = mins.length * hours.length <= 4 ? hours.flatMap(h => mins.map(m => `${pad(h)}:${pad(m)}`)).join(', ') : null;
  const at = times ? ` at ${times}` : '';
  let days: string;
  const dows = on(c.dow);
  const doms = on(c.dom, 1);
  const months = on(c.month, 1);
  if (all(c.dom, 1) && all(c.dow)) days = 'every day';
  else if (all(c.dom, 1) || (c.domStar && !c.dowStar))
    days = dows.length === 5 && dows.join() === '1,2,3,4,5' ? 'every weekday' : `every ${dows.map(d => DAY_NAMES[d]).join(', ')}`;
  else if (all(c.dow) || (c.dowStar && !c.domStar)) days = `on day ${doms.join(', ')} of the month`;
  else days = `on day ${doms.join(', ')} of the month or every ${dows.map(d => DAY_NAMES[d]).join(', ')}`;
  const inMonths = all(c.month, 1) ? '' : ` in ${months.map(m => MONTH_NAMES[m]).join(', ')}`;
  if (!times) return `${days}${inMonths}, ${mins.length} times an hour in ${hours.length} hours${zone}`;
  return `${days}${inMonths}${at}${zone}`;
}

/** Words for a schedule string, or the parser's error. */
export function scheduleWords(text: string | null | undefined): string {
  const p = parseCron(text);
  return p.ok ? cronWords(p.cron) : p.error;
}

/** The typical gap between runs (ms), from the next few runs. */
export function typicalGap(c: Cron, from: number): number {
  if (c.kind === 'every') return c.delayMs;
  const runs = runsAfter(c, from, 8);
  if (runs.length < 2) return 365 * 86_400_000;
  let min = Infinity;
  for (let i = 1; i < runs.length; i++) min = Math.min(min, runs[i] - runs[i - 1]);
  return min;
}
