/*
 * KINDS: the API version, plural and scope of every kind Cloister reads or
 * writes, for paths and permissions (src/api/apply.ts). Plain data: the
 * Headlamp classes made from it are in src/api/classes.ts.
 */

import { API_VERSION } from '../model/types';

export interface KindDef {
  apiVersion: string;
  plural: string;
  namespaced: boolean;
}

export const KINDS = {
  HostedCluster: { apiVersion: API_VERSION, plural: 'hostedclusters', namespaced: false },
  NodePool: { apiVersion: API_VERSION, plural: 'nodepools', namespaced: true },
  NodeProvider: { apiVersion: API_VERSION, plural: 'nodeproviders', namespaced: false },
  Host: { apiVersion: API_VERSION, plural: 'hosts', namespaced: true },
  BootMedia: { apiVersion: API_VERSION, plural: 'bootmedia', namespaced: true },
  CloisterConfig: { apiVersion: API_VERSION, plural: 'cloisterconfigs', namespaced: false },
  Secret: { apiVersion: 'v1', plural: 'secrets', namespaced: true },
  ConfigMap: { apiVersion: 'v1', plural: 'configmaps', namespaced: true },
  Namespace: { apiVersion: 'v1', plural: 'namespaces', namespaced: false },
  Pod: { apiVersion: 'v1', plural: 'pods', namespaced: true },
  Node: { apiVersion: 'v1', plural: 'nodes', namespaced: false },
  Event: { apiVersion: 'v1', plural: 'events', namespaced: true },
  StorageClass: { apiVersion: 'storage.k8s.io/v1', plural: 'storageclasses', namespaced: false },
} as const satisfies Record<string, KindDef>;

export type KindName = keyof typeof KINDS;
