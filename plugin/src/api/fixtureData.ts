/*
 * useCloister()'s value made from fixtures (src/model/fixtures.ts), for
 * tests of views: <CloisterContext.Provider value={fixtureData()}>. Not
 * used by the plugin itself.
 */

import { fixtureLists, NOW } from '../model/fixtures';
import { CloisterData, Lists, ListState, Permissions } from './context';
import { lookupFrom } from './lookup';

export const listOf = (items: any[]): ListState<any> => ({ items, error: null, loaded: true, missing: false, forbidden: false });
export const LOADING: ListState<any> = { items: [], error: null, loaded: false, missing: false, forbidden: false };
export const FORBIDDEN: ListState<any> = { items: [], error: { status: 403, message: 'Forbidden' }, loaded: true, missing: false, forbidden: true };

export const ALL_ALLOWED: Permissions = {
  manageClusters: true,
  managePools: true,
  scalePools: true,
  manageProviders: true,
  manageHosts: true,
  manageMedia: true,
  manageConfig: true,
  downloadMedia: true,
};

/** Every list of the scene, or the ones given instead (items, or a whole ListState such as FORBIDDEN). */
export function fixtureData(over: { [K in keyof Lists]?: any[] | ListState<any> } & Partial<Omit<CloisterData, keyof Lists>> = {}): CloisterData {
  const scene = fixtureLists() as Record<keyof Lists, any[]>;
  const lists = Object.fromEntries(
    (Object.keys(scene) as (keyof Lists)[]).map(k => {
      const o = over[k];
      return [k, o === undefined ? listOf(scene[k]) : Array.isArray(o) ? listOf(o) : o];
    })
  ) as unknown as Lists;
  const rest = Object.fromEntries(Object.entries(over).filter(([k]) => !(k in scene)));
  return {
    ...lists,
    cluster: 'lab',
    install: { status: 'ready' },
    capabilities: { gateway: 'ready', kubevirt: true, metrics: true, certManager: true, k4all: false },
    permissions: ALL_ALLOWED,
    config: (lists.configs.items[0] as CloisterData['config']) ?? null,
    now: NOW,
    known: { names: [], add: () => undefined, remove: () => undefined },
    get: lookupFrom(new Map<string, ListState<any>>([['HostedCluster', lists.clusters], ['NodePool', lists.pools], ['Host', lists.hosts], ['BootMedia', lists.media]])),
    refresh: () => undefined,
    ...rest,
  };
}
