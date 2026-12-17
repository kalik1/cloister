/*
 * A list read again every few seconds while a view is open: the pods and
 * events of a hosted cluster's two namespaces here, and everything inside
 * a hosted cluster (src/api/gateway.ts). A watch per list would hold many
 * connections for pages that are open for a minute.
 */

import React from 'react';
import { Obj } from '../model/types';
import { kget } from './client';

export interface PolledList<T extends Obj = Obj> {
  items: T[];
  loaded: boolean;
  /** Reading again (a manual refresh or a poll). */
  fetching: boolean;
  error: { status: number; message: string } | null;
  /** The API server cut the answer: this many objects were left out. */
  left: number;
  reload: () => void;
}

/** At most this many objects are read: the console shows, it does not mirror. */
export const POLL_LIMIT = 2000;

interface Answer {
  key: string | null;
  items: Obj[];
  loaded: boolean;
  error: PolledList['error'];
  left: number;
}

const NOTHING: Answer = { key: null, items: [], loaded: false, error: null, left: 0 };

/** `path` null: nothing is asked. A failed read keeps what was read before and says so in `error`. */
export function usePolledList<T extends Obj = Obj>(path: string | null, query: Record<string, string> = {}, every = 15_000): PolledList<T> {
  const key = path ? `${path}?${new URLSearchParams(query).toString()}` : null;
  const asked = React.useRef(query);
  asked.current = query;
  const [st, setSt] = React.useState<Answer>(NOTHING);
  const [fetching, setFetching] = React.useState(false);
  const [gen, setGen] = React.useState(0);
  React.useEffect(() => {
    if (!path || !key) return;
    let alive = true;
    let timer = 0;
    const ctrl = new AbortController();
    const read = async () => {
      setFetching(true);
      try {
        const l = await kget<{ kind?: string; items?: Obj[]; metadata?: { remainingItemCount?: number } }>(path, { limit: String(POLL_LIMIT), ...asked.current }, { signal: ctrl.signal });
        // Items of a list carry no kind: the list's says it.
        const kind = l.kind?.replace(/List$/, '');
        if (alive) setSt({ key, items: (l.items ?? []).map(i => ({ kind, ...i })), loaded: true, error: null, left: l.metadata?.remainingItemCount ?? 0 });
      } catch (e: any) {
        if (alive) setSt(p => ({ ...(p.key === key ? p : { ...NOTHING, key }), loaded: true, error: { status: Number(e?.status) || 0, message: String(e?.message ?? e) } }));
      }
      if (!alive) return;
      setFetching(false);
      timer = window.setTimeout(read, every);
    };
    read();
    return () => {
      alive = false;
      window.clearTimeout(timer);
      ctrl.abort();
    };
  }, [path, key, every, gen]);
  const reload = React.useCallback(() => setGen(g => g + 1), []);
  const mine = st.key === key ? st : NOTHING;
  return React.useMemo(() => ({ items: mine.items as T[], loaded: mine.loaded, error: mine.error, left: mine.left, fetching, reload }), [mine, fetching, reload]);
}
