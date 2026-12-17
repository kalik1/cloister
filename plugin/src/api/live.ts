/*
 * When a list last answered, and the last error: the top bar's live stamp.
 * Forbidden and missing lists are answers, not errors.
 */

import React from 'react';

let live: { at: number; error: string | null } = { at: 0, error: null };
const listeners = new Set<() => void>();

export function markAnswer(error: string | null) {
  live = { at: error ? live.at : Date.now(), error };
  listeners.forEach(l => l());
}

export function useLiveStamp(): { at: number; error: string | null } {
  return React.useSyncExternalStore(
    l => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => live
  );
}
