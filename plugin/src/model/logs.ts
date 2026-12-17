/*
 * Log lines of the control plane's components and of hosted pods, read
 * into time, level and message: Kubernetes' own format (klog:
 * "I1217 15:04:05.123456 1 file.go:12] text"), JSON lines (etcd, Calico,
 * CoreDNS plugins) and anything else as it is. The API server puts an RFC
 * 3339 time before each line (timestamps=true).
 */

export type LogLevel = 'debug' | 'info' | 'warn' | 'error';

export interface LogLine {
  time: number | null;
  level: LogLevel | null;
  msg: string;
  raw: string;
}

const LEVELS: Record<string, LogLevel> = {
  i: 'info', w: 'warn', e: 'error', f: 'error',
  trace: 'debug', debug: 'debug', info: 'info', notice: 'info', warn: 'warn', warning: 'warn', error: 'error', err: 'error', fatal: 'error', panic: 'error', dpanic: 'error',
};

const STAMP = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d))\s?/;
const KLOG = /^([IWEF])\d{4} \d\d:\d\d:\d\d\.\d+\s+\d+ ([^\]]+)\] (.*)$/;

/** Fields of a JSON line that are shown on their own, or not at all; the rest follows the message. */
const SHOWN = new Set(['level', 'lvl', 'severity', 'msg', 'message', 'ts', 'time', 'caller']);

export function parseLogLine(raw: string): LogLine {
  const stamp = STAMP.exec(raw);
  const body = stamp ? raw.slice(stamp[0].length) : raw;
  const t = stamp ? Date.parse(stamp[1]) : NaN;
  const time = isNaN(t) ? null : t;
  const k = KLOG.exec(body);
  if (k) return { time, level: LEVELS[k[1].toLowerCase()], msg: k[3], raw };
  if (body.startsWith('{')) {
    try {
      const j = JSON.parse(body) as Record<string, unknown>;
      const msg = j.msg ?? j.message;
      if (typeof msg === 'string') {
        const { level, lvl, severity } = j;
        const more = Object.entries(j).filter(([n]) => !SHOWN.has(n)).map(([n, v]) => `${n}=${typeof v === 'string' ? v : JSON.stringify(v)}`).join(' ');
        return { time, level: LEVELS[String(level ?? lvl ?? severity ?? '').toLowerCase()] ?? null, msg: more ? `${msg}  ${more}` : msg, raw };
      }
    } catch {
      /* not JSON after all: shown as it is */
    }
  }
  const l = /(?:^|[\s[])(?:level=)?"?(DEBUG|INFO|WARN|WARNING|ERROR|FATAL|debug|info|warning|warn|error|fatal)"?[\]\s:]/.exec(body.slice(0, 80));
  return { time, level: l ? LEVELS[l[1].toLowerCase()] : null, msg: body, raw };
}

export const LOG_RANK: Record<LogLevel, number> = { debug: 0, info: 1, warn: 2, error: 3 };

/** The lines at or above a level that hold the words; a line without a level counts as information. */
export function filterLines(lines: LogLine[], level: LogLevel, q: string): LogLine[] {
  const words = q.trim().toLowerCase();
  return lines.filter(l => LOG_RANK[l.level ?? 'info'] >= LOG_RANK[level] && (!words || l.raw.toLowerCase().includes(words)));
}
