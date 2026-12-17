/*
 * Per-browser preferences, kept in localStorage: the Kubernetes details
 * switch (field names next to the words for people), the list's look, and
 * the clusters opened by name where the role cannot list them.
 */

import React from 'react';

export interface Settings {
  /** Show Kubernetes field names and object details. */
  details: boolean;
  /** How the clusters list looks. */
  clusterLayout: 'table' | 'cards';
  /** Hosted clusters opened by name, per management cluster. */
  known: Record<string, string[]>;
  /** The lifetime last chosen for a kubeconfig, in seconds. */
  kubeconfigTTL: number;
}

const DEFAULTS: Settings = { details: false, clusterLayout: 'cards', known: {}, kubeconfigTTL: 8 * 3600 };
const KEY = 'cloister.settings';

function load(): Settings {
  try {
    const raw = window.localStorage.getItem(KEY);
    return { ...DEFAULTS, ...(raw ? JSON.parse(raw) : {}) };
  } catch {
    return DEFAULTS;
  }
}

const Ctx = React.createContext<[Settings, (p: Partial<Settings>) => void]>([DEFAULTS, () => undefined]);

export function SettingsProvider({ children }: { children: React.ReactNode }) {
  const [s, setS] = React.useState<Settings>(load);
  const update = React.useCallback((p: Partial<Settings>) => {
    setS(prev => {
      const next = { ...prev, ...p };
      try {
        window.localStorage.setItem(KEY, JSON.stringify(next));
      } catch {
        /* storage unavailable: keep in memory */
      }
      return next;
    });
  }, []);
  const value = React.useMemo(() => [s, update] as [Settings, (p: Partial<Settings>) => void], [s, update]);
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useSettings() {
  return React.useContext(Ctx);
}

const NONE: string[] = [];

/** The hosted clusters opened by name on this management cluster, and how to add or forget one. */
export function useKnownClusters(cluster: string): { names: string[]; add: (name: string) => void; remove: (name: string) => void } {
  const [settings, update] = useSettings();
  const names = settings.known[cluster] ?? NONE;
  return React.useMemo(() => {
    const set = (next: string[]) => update({ known: { ...settings.known, [cluster]: next } });
    return {
      names,
      add: (name: string) => set([...new Set([...names, name])].sort()),
      remove: (name: string) => set(names.filter(n => n !== name)),
    };
  }, [names, settings.known, cluster, update]);
}
