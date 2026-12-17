import { bytes, clip, count, goDurationWords, listWords, parseGoDuration, parseQuantity, percent, relative, spanShort, spanWords, toGoDuration } from './format';

describe('format', () => {
  it('parses and writes Go durations', () => {
    expect(parseGoDuration('720h0m0s')).toBe(720 * 3_600_000);
    expect(parseGoDuration('1h30m')).toBe(5_400_000);
    expect(parseGoDuration('1.5h')).toBe(5_400_000);
    expect(parseGoDuration('250ms')).toBe(250);
    expect(parseGoDuration('0')).toBe(0);
    expect(parseGoDuration('30d')).toBeNull();
    expect(parseGoDuration('')).toBeNull();
    expect(toGoDuration(720 * 3_600_000)).toBe('720h0m0s');
    expect(toGoDuration(90_000)).toBe('1m30s');
  });

  it('says spans for people', () => {
    expect(goDurationWords('720h0m0s')).toBe('30 days');
    expect(spanWords(36 * 3_600_000)).toBe('1 day 12 hours');
    expect(spanWords(65 * 60_000)).toBe('1 hour 5 minutes');
    expect(spanWords(45_000)).toBe('45 seconds');
    expect(spanShort(3 * 86_400_000)).toBe('3 d');
    expect(relative(1000, 1000 + 3 * 60_000)).toBe('3 min ago');
    expect(relative(1000 + 7_200_000, 1000)).toBe('in 2 h');
  });

  it('bytes, quantities, counts', () => {
    expect(bytes(1536)).toBe('1.50 KiB');
    expect(bytes(5 * 2 ** 30)).toBe('5.00 GiB');
    expect(parseQuantity('10Gi')).toBe(10 * 2 ** 30);
    expect(parseQuantity('1.5k')).toBe(1500);
    expect(count(1, 'node')).toBe('1 node');
    expect(count(2, 'entry', 'entries')).toBe('2 entries');
    expect(listWords(['a', 'b', 'c'])).toBe('a, b and c');
    expect(percent(5, 10)).toBe(50);
    expect(percent(5, 0)).toBeNull();
  });
});

describe('clip', () => {
  it('cuts a long message with a mark, and leaves a short one as it is', () => {
    expect(clip('short', 10)).toBe('short');
    expect(clip('exactly10!', 10)).toBe('exactly10!');
    const c = clip('dial tcp: lookup minio-gone.minio.svc on 10.96.0.10:53: no such host', 30);
    expect(c.length).toBeLessThanOrEqual(30);
    expect(c.endsWith('…')).toBe(true);
    expect(c).toBe('dial tcp: lookup minio-gone.m…');
    expect(clip(undefined, 10)).toBe('');
  });
});
