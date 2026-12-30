/*
 * The client of Cloister's aggregated API (docs/ARCHITECTURE.md "Gateway
 * API"): the hosted cluster's own API through a proxy, new kubeconfigs,
 * join tokens, downloads of boot media. The API server authenticates the
 * user; the gateway asks it what they may do, and speaks to the hosted
 * cluster as them. What it answers (a kubeconfig, a token) goes to the
 * person who asked and is never kept, logged or put in the activity list.
 */

import { GATEWAY_VERSION, Obj } from '../model/types';
import { kpost, ktext } from './client';
import { PolledList, usePolledList } from './polled';

const base = `/apis/${GATEWAY_VERSION}`;
const of = (cluster: string) => `${base}/hostedclusters/${encodeURIComponent(cluster)}`;

/** A path of the hosted cluster's API ("/api/v1/pods") as a path of this cluster's. */
export const hostedPath = (cluster: string, path: string) => `${of(cluster)}/proxy/${path.replace(/^\//, '')}`;

/** The log of a container in the hosted cluster. */
export function hostedLog(cluster: string, ns: string, pod: string, query: Record<string, string>): Promise<string> {
  return ktext(hostedPath(cluster, `/api/v1/namespaces/${encodeURIComponent(ns)}/pods/${encodeURIComponent(pod)}/log`), query);
}

export type KubeconfigRole = 'viewer' | 'admin';

export interface KubeconfigAnswer {
  kubeconfig: string;
  expiresAt: string;
}

export const newKubeconfig = (cluster: string, role: KubeconfigRole, ttlSeconds: number): Promise<KubeconfigAnswer> => kpost(`${of(cluster)}/kubeconfig`, { role, ttlSeconds });

export interface JoinTokenAnswer {
  command: string;
  script: string;
  expiresAt: string;
}

export const newJoinToken = (cluster: string, ttlSeconds: number): Promise<JoinTokenAnswer> => kpost(`${of(cluster)}/jointoken`, { ttlSeconds });

/** What a person sets in the DHCP server of the network. Cloister runs none. The gateway makes all of it. */
export interface NetworkStart {
  /** The boot server's folder for this media. */
  folder: string;
  rules: { client: string; match: string; bootFile: string; also: string }[];
  /** Brings the files to the TFTP server. */
  fetchFiles: string;
  /** Whole configurations of dnsmasq: with TFTP, and for UEFI HTTP Boot. */
  dnsmasqTFTP: string;
  dnsmasqHTTP: string;
}

export interface MediaDownload {
  isoURL: string;
  /** Left out when the boot server has no plain HTTP port. */
  ipxeURL?: string;
  ipxeExpiresAt?: string;
  /** Left out with ipxeURL, and by an older gateway. */
  network?: NetworkStart;
  expiresAt: string;
}

/** A signed address of the boot server, valid 10 minutes. */
export const downloadMedia = (name: string): Promise<MediaDownload> => kpost(`${base}/bootmedia/${encodeURIComponent(name)}/download`, {});

export type HostedList<T extends Obj = Obj> = PolledList<T>;

/** A list of the hosted cluster ("/api/v1/pods") through the gateway, read again every `every` ms while the view is open. */
export function useHostedList<T extends Obj = Obj>(cluster: string, path: string | null, every = 15_000, query?: Record<string, string>): HostedList<T> {
  return usePolledList<T>(path ? hostedPath(cluster, path) : null, query, every);
}

/** Why the gateway did not give something, in words and with what to do. */
export function gatewayErrorWords(e: { status?: number; message?: string }, what: string): string {
  switch (e.status) {
    case 401:
    case 403:
      return `Your role cannot read ${what} of this hosted cluster. Ask for a place in its access list (Access tab), or for the cloister-viewer role.`;
    case 404:
      return `The hosted cluster does not serve ${what}.`;
    case 502:
    case 503:
    case 504:
      return 'The gateway does not reach the hosted API server. It may be starting or restarting: the Control plane tab says more. Cloister tries again on its own.';
    case 408:
    case 0:
    case undefined:
      return 'No answer came in time. Cloister tries again on its own.';
    default:
      return e.message || 'The request failed.';
  }
}
