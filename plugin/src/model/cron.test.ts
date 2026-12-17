import { cronWords, nextAfter, parseCron, runsAfter, scheduleWords, typicalGap } from './cron';

const T = (s: string) => Date.parse(s);
const iso = (n: number | null) => (n === null ? null : new Date(n).toISOString());
const cron = (s: string) => {
  const p = parseCron(s);
  if (!p.ok) throw new Error(p.error);
  return p.cron;
};

describe('parseCron (robfig/cron v3 ParseStandard)', () => {
  it('takes five fields, names, ranges, lists and steps', () => {
    for (const s of ['0 2 * * *', '*/15 * * * *', '0 0 * * mon-fri', '5,35 1-3 1 jan,jul ?', '0 */6 * * *', '30 4 1,15 * 0'])
      expect(parseCron(s).ok, s).toBe(true);
  });

  it('refuses what cron refuses, with its words', () => {
    expect(parseCron('')).toEqual({ ok: false, error: 'Schedule must be a non-empty valid Cron expression' });
    expect(parseCron('0 2 * *')).toMatchObject({ ok: false, error: expect.stringContaining('expected exactly 5 fields, found 4') });
    expect(parseCron('0 0 2 * * *')).toMatchObject({ ok: false, error: expect.stringContaining('expected exactly 5 fields, found 6') });
    expect(parseCron('0 0 * * 7')).toMatchObject({ ok: false, error: expect.stringContaining('above maximum (6)') });
    expect(parseCron('60 * * * *')).toMatchObject({ ok: false, error: expect.stringContaining('above maximum (59)') });
    expect(parseCron('0 0 0 * *')).toMatchObject({ ok: false, error: expect.stringContaining('below minimum (1)') });
    expect(parseCron('5-1 * * * *')).toMatchObject({ ok: false, error: expect.stringContaining('beyond end of range') });
    expect(parseCron('*/0 * * * *')).toMatchObject({ ok: false, error: expect.stringContaining('positive number') });
    expect(parseCron('@sometimes')).toMatchObject({ ok: false, error: expect.stringContaining('unrecognized descriptor') });
    expect(parseCron('@every banana')).toMatchObject({ ok: false, error: expect.stringContaining('failed to parse duration') });
    expect(parseCron('CRON_TZ=Mars/Olympus 0 2 * * *')).toMatchObject({ ok: false, error: expect.stringContaining('unknown time zone') });
  });

  it('reads descriptors and @every', () => {
    expect(cron('@daily').kind).toBe('spec');
    expect(cron('@every 6h')).toMatchObject({ kind: 'every', delayMs: 6 * 3_600_000 });
    expect(cron('@every 1500ms')).toMatchObject({ kind: 'every', delayMs: 1000 });
    expect(cron('@every 100ms')).toMatchObject({ kind: 'every', delayMs: 1000 });
  });

  it('reads a time zone prefix', () => {
    expect(cron('CRON_TZ=Europe/Rome 0 2 * * *').tz).toBe('Europe/Rome');
    expect(cron('TZ=UTC 0 2 * * *').tz).toBe('UTC');
    expect(cron('0 2 * * *').tz).toBe('UTC');
  });
});

describe('nextAfter', () => {
  it('is strictly after, at second 0', () => {
    expect(iso(nextAfter(cron('0 2 * * *'), T('2026-12-14T01:59:59Z')))).toBe('2026-12-14T02:00:00.000Z');
    expect(iso(nextAfter(cron('0 2 * * *'), T('2026-12-14T02:00:00Z')))).toBe('2026-12-15T02:00:00.000Z');
    expect(iso(nextAfter(cron('*/15 * * * *'), T('2026-12-14T10:07:30Z')))).toBe('2026-12-14T10:15:00.000Z');
  });

  it('wraps months and years', () => {
    expect(iso(nextAfter(cron('0 0 1 * *'), T('2026-12-14T00:00:00Z')))).toBe('2027-01-01T00:00:00.000Z');
    expect(iso(nextAfter(cron('@yearly'), T('2026-06-01T00:00:00Z')))).toBe('2027-01-01T00:00:00.000Z');
    expect(iso(nextAfter(cron('0 0 29 2 *'), T('2026-03-01T00:00:00Z')))).toBe('2028-02-29T00:00:00.000Z');
  });

  it('days: both restricted means either; a star means both', () => {
    // 2026-12-14 is a Monday.
    expect(iso(nextAfter(cron('0 0 20 * 3'), T('2026-12-14T12:00:00Z')))).toBe('2026-12-16T00:00:00.000Z');
    expect(iso(nextAfter(cron('0 0 * * 3'), T('2026-12-14T12:00:00Z')))).toBe('2026-12-16T00:00:00.000Z');
    expect(iso(nextAfter(cron('0 0 20 * *'), T('2026-12-14T12:00:00Z')))).toBe('2026-12-20T00:00:00.000Z');
    // "*/2" in day of week is not a star: OR with day of month.
    expect(iso(nextAfter(cron('0 0 20 * */2'), T('2026-12-14T12:00:00Z')))).toBe('2026-12-15T00:00:00.000Z');
  });

  it('N/step runs from N to the maximum', () => {
    expect(runsAfter(cron('10/20 * * * *'), T('2026-12-14T10:00:00Z'), 4).map(iso)).toEqual([
      '2026-12-14T10:10:00.000Z',
      '2026-12-14T10:30:00.000Z',
      '2026-12-14T10:50:00.000Z',
      '2026-12-14T11:10:00.000Z',
    ]);
  });

  it('@every counts from the given time, rounded down to the second', () => {
    expect(iso(nextAfter(cron('@every 6h'), T('2026-12-14T02:00:00.750Z')))).toBe('2026-12-14T08:00:00.000Z');
  });

  it('a time zone shifts the wall clock', () => {
    // 02:00 in Rome in winter is 01:00 UTC; in summer 00:00 UTC.
    expect(iso(nextAfter(cron('CRON_TZ=Europe/Rome 0 2 * * *'), T('2026-12-14T12:00:00Z')))).toBe('2026-12-15T01:00:00.000Z');
    expect(iso(nextAfter(cron('CRON_TZ=Europe/Rome 0 2 * * *'), T('2026-07-14T12:00:00Z')))).toBe('2026-07-15T00:00:00.000Z');
  });

  it('gives up after five years without a match', () => {
    expect(nextAfter(cron('0 0 31 2 *'), T('2026-12-14T00:00:00Z'))).toBeNull();
  });
});

describe('words', () => {
  it('says the common schedules plainly', () => {
    expect(scheduleWords('0 2 * * *')).toBe('every day at 02:00 (UTC)');
    expect(scheduleWords('*/15 * * * *')).toBe('every 15 minutes');
    expect(scheduleWords('@hourly')).toBe('every hour, on the hour');
    expect(scheduleWords('0 */6 * * *')).toBe('every 6 hours at 00 past (UTC)');
    expect(scheduleWords('30 1 * * 1-5')).toBe('every weekday at 01:30 (UTC)');
    expect(scheduleWords('0 3 * * 0')).toBe('every Sunday at 03:00 (UTC)');
    expect(scheduleWords('0 4 1 * *')).toBe('on day 1 of the month at 04:00 (UTC)');
    expect(scheduleWords('@every 6h')).toBe('every 6 hours, counted from the last run');
    expect(scheduleWords('CRON_TZ=Europe/Rome 0 2 * * *')).toBe('every day at 02:00 (Europe/Rome)');
    expect(scheduleWords('nope')).toMatch(/invalid schedule/);
  });

  it('gives the gap between runs', () => {
    expect(typicalGap(cron('*/15 * * * *'), T('2026-12-14T00:00:00Z'))).toBe(15 * 60_000);
    expect(typicalGap(cron('@every 2h'), 0)).toBe(7_200_000);
    expect(cronWords(cron('0 2 * * *'))).toContain('02:00');
  });
});
