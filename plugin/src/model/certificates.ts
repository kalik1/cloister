/* The control plane's certificates with their dates (HostedCluster.status.certificates), and which need a look. */

import { ms } from './format';
import { Tone } from './phase';
import { CertificateStatus } from './types';

const TITLES: Record<string, string> = {
  'cluster-ca': "The cluster's authority",
  ca: "The cluster's authority",
  'etcd-ca': "etcd's authority",
  'etcd-server': 'etcd, for its clients',
  'etcd-peer': 'etcd, between its members',
  'etcd-client': 'The API server, towards etcd',
  apiserver: 'API server',
  'apiserver-kubelet-client': 'The API server, towards the nodes',
  'front-proxy-ca': "The extension APIs' authority",
  'front-proxy-client': 'The API server, towards extension APIs',
  konnectivity: 'Tunnel to the nodes',
};

export interface CertificateRow {
  name: string;
  title: string;
  end: number | null;
  renews: number | null;
  tone: Tone;
  word: string;
  message?: string;
}

const DAY = 86_400_000;
/** Renewal is automatic and happens weeks before: one that is this close was not renewed. */
const SOON = 14 * DAY;

export function certificateRows(list: CertificateStatus[], now: number): CertificateRow[] {
  return list.map(c => {
    const end = ms(c.notAfter);
    const [tone, word]: [Tone, string] = end === null ? ['idle', 'No date'] : end <= now ? ['err', 'Expired'] : end - now < SOON ? ['warn', 'Ends soon'] : ['ok', 'Valid'];
    return { name: c.name, title: TITLES[c.name] ?? c.name, end, renews: ms(c.renewsAt), tone, word, message: c.message };
  });
}
