/*
 * What Kubernetes says about some objects of one namespace (its Events),
 * newest first. Read while a page shows them: events live an hour and are
 * many, so the console does not watch them all.
 */

import React from 'react';
import { errorText, kget } from '../../api/client';
import { Obj } from '../../model/types';

export interface EventLine {
  key: string;
  about: string;
  kind: string;
  reason: string;
  message: string;
  warning: boolean;
  at: string;
  times: number;
}

type RawEvent = Obj & { involvedObject?: { kind?: string; name?: string }; reason?: string; message?: string; type?: string; lastTimestamp?: string; eventTime?: string; firstTimestamp?: string; count?: number; series?: { count?: number; lastObservedTime?: string } };

export function eventLines(items: RawEvent[], about: (kind: string, name: string) => boolean): EventLine[] {
  return items
    .filter(e => about(e.involvedObject?.kind ?? '', e.involvedObject?.name ?? ''))
    .map(e => ({
      key: e.metadata.uid ?? e.metadata.name,
      about: e.involvedObject?.name ?? '',
      kind: e.involvedObject?.kind ?? '',
      reason: e.reason ?? '',
      message: e.message ?? '',
      warning: e.type === 'Warning',
      at: e.series?.lastObservedTime ?? e.lastTimestamp ?? e.eventTime ?? e.firstTimestamp ?? e.metadata.creationTimestamp ?? '',
      times: e.series?.count ?? e.count ?? 1,
    }))
    .sort((a, b) => (a.at < b.at ? 1 : -1));
}

const EVERY = 15_000;

export function useEvents(namespace: string | undefined, about: (kind: string, name: string) => boolean): { lines: EventLine[] | null; error: string | null } {
  const [st, setSt] = React.useState<{ items: RawEvent[] | null; error: string | null }>({ items: null, error: null });
  React.useEffect(() => {
    if (!namespace) return;
    let alive = true;
    const read = () =>
      kget<{ items?: RawEvent[] }>(`/api/v1/namespaces/${encodeURIComponent(namespace)}/events`).then(
        l => alive && setSt({ items: l.items ?? [], error: null }),
        e => alive && setSt(s => ({ items: s.items, error: errorText(e) }))
      );
    read();
    const id = window.setInterval(read, EVERY);
    return () => {
      alive = false;
      window.clearInterval(id);
    };
  }, [namespace]);
  return { lines: st.items && eventLines(st.items, about), error: st.error };
}
