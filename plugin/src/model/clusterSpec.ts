/*
 * The new-cluster flow's data: a HostedCluster and its first pools, edited
 * together (the simple questions and the full form work on the same two
 * objects), and everything that can be wrong with them before the API
 * server sees them.
 */

import { networkNameProblem, runtimeClassNameProblem } from './allowed';
import { controlPlaneFootprint, Footprint, mostNodes, nodeNeeds, times } from './clusterSpecCapacity';
import { cidrProblem, firstOverlap, freeRange, isIP, nodesOfPodRange, overlaps,parseCidr } from './clusterSpecCidr';
import { poolWithPreset, PresetId, PRESETS, without,withPreset } from './clusterSpecPresets';
import { parseCron } from './cron';
import { bytes, count, listWords } from './format';
import { headlampBlock } from './headlamp';
import { LEVEL_MEANING, outsidePools, poolLevel, weakest } from './isolation';
import { clusterNameProblem, cpNamespace, nodesNamespace } from './names';
import { blocking, FieldProblem, newPool, poolProblems } from './poolSpec';
import { getAt, quantity, quantityProblem } from './schemaForm';
import { API_VERSION, CloisterConfig, ComponentSpec, EndpointType, HostedCluster, HostedClusterSpec, IsolationLevel, NodePool, NodeProvider, PlatformStatus, Subject } from './types';
import { compareVersions } from './version';

export interface ClusterDraft {
  cluster: HostedCluster;
  pools: NodePool[];
}

/** What the API server writes when a network is left out (operator/api NetworkingSpec). */
export const NETWORK_DEFAULTS = { podCIDR: '10.244.0.0/16', serviceCIDR: '10.112.0.0/16', dnsDomain: 'cluster.local', cni: 'Calico' } as const;

/** The networks of the management cluster no hosted cluster may reuse: found by Cloister, and added by people. */
export function managementRanges(config: CloisterConfig | null | undefined): string[] {
  return [...new Set([...(config?.status?.platform?.managementCIDRs ?? []), ...(config?.spec?.managementCIDRs ?? [])])];
}

/** Versions offered for a new cluster, newest first. */
export const offeredVersions = (config: CloisterConfig | null | undefined) => [...(config?.status?.kubernetesVersions ?? [])].sort((a, b) => compareVersions(b, a));

export const defaultVersion = (config: CloisterConfig | null | undefined) => config?.spec?.defaults?.kubernetesVersion || offeredVersions(config)[0] || '';

/** A draft with good defaults: the installation's, networks that are free here, one pool of the provider. */
export function newDraft(o: { name: string; config?: CloisterConfig | null; provider?: NodeProvider; preset?: PresetId; version?: string }): ClusterDraft {
  const avoid = managementRanges(o.config);
  const podCIDR = freeRange(NETWORK_DEFAULTS.podCIDR, avoid);
  const serviceCIDR = freeRange(NETWORK_DEFAULTS.serviceCIDR, [...avoid, podCIDR]);
  const preset = PRESETS.find(p => p.id === (o.preset ?? 'try'))!;
  const d = o.config?.spec?.defaults;
  const cluster: HostedCluster = {
    apiVersion: API_VERSION,
    kind: 'HostedCluster',
    metadata: { name: o.name },
    spec: withPreset(
      {
        kubernetesVersion: o.version || defaultVersion(o.config),
        endpoint: { type: d?.endpoint ?? 'NodePort' },
        networking: { ...NETWORK_DEFAULTS, podCIDR, serviceCIDR },
        ...(o.provider?.spec.type === 'ClusterAPI' ? { infrastructureProvider: o.provider.metadata.name } : {}),
      },
      preset
    ),
  };
  const pool = newPool({ cluster: o.name, provider: o.provider?.metadata.name ?? '', name: 'workers', sshAuthorizedKeys: d?.sshAuthorizedKeys });
  return { cluster, pools: [{ ...pool, spec: poolWithPreset(pool.spec, preset, o.provider) }] };
}

/** The draft under another name: its pools follow it. */
export function renamed(d: ClusterDraft, name: string): ClusterDraft {
  return {
    cluster: { ...d.cluster, metadata: { ...d.cluster.metadata, name } },
    pools: d.pools.map(p => ({ ...p, metadata: { ...p.metadata, namespace: cpNamespace(name) }, spec: { ...p.spec, clusterName: name } })),
  };
}

export function withSize(d: ClusterDraft, id: PresetId, providers: NodeProvider[]): ClusterDraft {
  const preset = PRESETS.find(p => p.id === id)!;
  const [first, ...rest] = d.pools;
  return {
    cluster: { ...d.cluster, spec: withPreset(d.cluster.spec, preset) },
    pools: first ? [{ ...first, spec: poolWithPreset(first.spec, preset, providers.find(p => p.metadata.name === first.spec.provider)) }, ...rest] : rest,
  };
}

/**
 * The first pool moved to another provider. An external provider owns the
 * whole cluster: the other pools go with it. The consent to share the
 * kernel goes when no pool needs it any more.
 */
export function withProvider(d: ClusterDraft, provider: NodeProvider, id: PresetId): ClusterDraft {
  const preset = PRESETS.find(p => p.id === id)!;
  const external = provider.spec.type === 'ClusterAPI';
  const owned = !!d.cluster.spec.infrastructureProvider;
  const spec = without(d.cluster.spec, 'infrastructureProvider');
  const base = d.pools[0] ?? newPool({ cluster: d.cluster.metadata.name, provider: provider.metadata.name, name: 'workers' });
  const first: NodePool = { ...base, spec: poolWithPreset({ ...base.spec, provider: provider.metadata.name, parameters: undefined }, preset, provider) };
  const others = external || owned ? [] : d.pools.slice(1);
  // Consent was given for the nodes chosen before, not for these.
  const isolation = without(spec.isolation, 'allowSharedKernel');
  return {
    cluster: {
      ...d.cluster,
      spec: {
        ...spec,
        ...(Object.keys(isolation).length ? { isolation } : { isolation: undefined }),
        ...(external ? { infrastructureProvider: provider.metadata.name } : {}),
      },
    },
    pools: [first, ...others],
  };
}

/* ------------------------------------------------------------- endpoint */

export interface EndpointChoice {
  type: EndpointType;
  title: string;
  text: string;
  /** Why it cannot be chosen here, with what would change that. */
  reason: string | null;
}

/** How the hosted API server can be reached on this platform. */
export function endpointChoices(platform: PlatformStatus | undefined, config: CloisterConfig | null | undefined, name: string, providers: NodeProvider[] = []): EndpointChoice[] {
  const domain = config?.spec?.ingressDomain || platform?.ingressDomain;
  const address = config?.spec?.nodeAddress || platform?.nodeAddress;
  const outside = providers.find(p => p.spec.type === 'ClusterAPI' || p.spec.driver === 'metal');
  return [
    { type: 'NodePort', title: 'A port of this cluster', text: `https://${address ?? '<node address>'}:<a free port>. It works everywhere, also for physical machines.`, reason: null },
    {
      type: 'LoadBalancer',
      title: 'An address of its own',
      text: `A load balancer address with port 6443${platform?.loadBalancer ? `, from ${platform.loadBalancer}` : ''}.`,
      reason: platform && !platform.loadBalancer ? 'This cluster has no load balancer (MetalLB, kube-vip or a cloud). Install one to offer it.' : null,
    },
    {
      type: 'Passthrough',
      title: 'A name on port 443',
      text: `https://${domain ? `api.${name || '<name>'}.${domain}` : '<a name>'}: friendly to firewalls. Traefik passes the connection on by name; only the hosted API server decrypts it. The nodes use an address inside this cluster, so they can be virtual machines or pods, not physical or cloud machines.`,
      reason:
        platform && !platform.traefik
          ? 'This cluster has no Traefik, which would pass the connection on.'
          : outside
          ? `${outside.spec.displayName} cannot use it: people reach the name, but nodes need an address of their own, and with this choice it is inside this cluster.`
          : platform && !domain
          ? 'No ingress domain is known. Set one under Settings, Network.'
          : null,
    },
  ];
}

/* ------------------------------------------------------------- problems */

export interface ClusterContext {
  config?: CloisterConfig | null;
  clusters?: HostedCluster[];
  providers?: NodeProvider[];
  namespaces?: string[];
  /** The spec as it is stored, when an existing cluster is edited. */
  existing?: HostedCluster | null;
}

type Say = (field: string, text: string | null | undefined, warn?: boolean) => void;

/**
 * Why Kubernetes would refuse the schedule of the snapshots' CronJob, or
 * null. Nothing checks it before: the API server stores any text, and a bad
 * one shows only when the operator cannot make the CronJob. A time zone in
 * the text is refused with the zone the operator sets (UTC).
 */
export function scheduleProblem(schedule: string): string | null {
  if (/TZ/.test(schedule)) return 'Write it without a time zone: snapshots are planned in UTC.';
  const p = parseCron(schedule);
  return p.ok ? null : `Kubernetes refuses it (${p.error.replace(/^invalid schedule: /, '')}). Write five fields, as "0 */6 * * *", or @daily, or @every 6h.`;
}

const DNS_NAME = /^(\*\.)?[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$/;

/** Ranges for network rules: a single address is a range too, and one given by any of its addresses is understood. */
function listProblems(say: Say, field: string, list: string[] | undefined) {
  for (const x of list ?? []) if (!isIP(x) && !parseCidr(x)) say(field, `${x} is not a network: write it as 192.0.2.0/24.`);
}

function networkProblems(say: Say, s: HostedClusterSpec, pools: NodePool[], ctx: ClusterContext) {
  const pod = s.networking?.podCIDR ?? NETWORK_DEFAULTS.podCIDR;
  const svc = s.networking?.serviceCIDR ?? NETWORK_DEFAULTS.serviceCIDR;
  const badPod = cidrProblem(pod);
  const badSvc = cidrProblem(svc);
  say('networking.podCIDR', badPod);
  say('networking.serviceCIDR', badSvc);
  const dns = s.networking?.dnsDomain;
  if (dns && (!DNS_NAME.test(dns) || !dns.includes('.'))) say('networking.dnsDomain', 'A domain in lower case with a dot, as cluster.local.');
  if (badPod || badSvc) return;
  const p = parseCidr(pod)!;
  const v = parseCidr(svc)!;
  // The operator's limits (operator/internal/core/cluster_validate.go).
  if (p.v === 6 || p.prefix > 22) say('networking.podCIDR', 'An IPv4 network of /22 or larger, as 10.244.0.0/16: each node takes a /24 of it.');
  if (v.v === 6 || v.prefix > 24 || v.prefix < 12) say('networking.serviceCIDR', 'An IPv4 network between /12 and /24, as 10.112.0.0/16.');
  else if (overlaps(p, v)) say('networking.serviceCIDR', `It overlaps the pod network ${pod}.`);
  const mgmt = managementRanges(ctx.config);
  for (const [field, range, what] of [['networking.podCIDR', pod, 'Pods'], ['networking.serviceCIDR', svc, 'Services']] as const) {
    const hit = firstOverlap(range, mgmt);
    if (hit) say(field, `It overlaps ${hit}, a network of this cluster. ${what} in it would hide real addresses, such as the API server's. Free: ${freeRange(range, [...mgmt, pod, svc])}.`);
  }
  const room = nodesOfPodRange(pod);
  const want = pools.reduce((n, x) => n + mostNodes(x), 0);
  if (room !== null && want > room) say('networking.podCIDR', `Room for ${count(room, 'node')} (a /24 each), and the pools may have ${want}.`);
}

/** Other hosted clusters that use the same networks: no problem while they stay apart, worth knowing. */
export function sharedRanges(s: HostedClusterSpec, name: string, clusters: HostedCluster[]): string[] {
  const mine = [s.networking?.podCIDR ?? NETWORK_DEFAULTS.podCIDR, s.networking?.serviceCIDR ?? NETWORK_DEFAULTS.serviceCIDR];
  return clusters
    .filter(c => c.metadata.name !== name)
    .filter(c => mine.some(r => firstOverlap(r, [c.spec.networking?.podCIDR ?? NETWORK_DEFAULTS.podCIDR, c.spec.networking?.serviceCIDR ?? NETWORK_DEFAULTS.serviceCIDR])))
    .map(c => c.metadata.name);
}

/** Ranges that meet no network of this cluster and no other hosted cluster. */
export function uniqueRanges(ctx: Pick<ClusterContext, 'config' | 'clusters'>, name: string): { podCIDR: string; serviceCIDR: string } {
  const taken = (ctx.clusters ?? []).filter(c => c.metadata.name !== name).flatMap(c => [c.spec.networking?.podCIDR ?? NETWORK_DEFAULTS.podCIDR, c.spec.networking?.serviceCIDR ?? NETWORK_DEFAULTS.serviceCIDR]);
  const avoid = [...managementRanges(ctx.config), ...taken];
  const podCIDR = freeRange(NETWORK_DEFAULTS.podCIDR, avoid);
  return { podCIDR, serviceCIDR: freeRange(NETWORK_DEFAULTS.serviceCIDR, [...avoid, podCIDR]) };
}

function endpointProblems(say: Say, s: HostedClusterSpec, pools: NodePool[], ctx: ClusterContext) {
  const e = s.endpoint ?? {};
  const type = e.type ?? 'NodePort';
  const platform = ctx.config?.status?.platform;
  if (!ctx.existing) {
    const used = (ctx.providers ?? []).filter(p => pools.some(x => x.spec.provider === p.metadata.name));
    const choice = endpointChoices(platform, ctx.config, '', used).find(c => c.type === type);
    if (choice?.reason && !(type === 'Passthrough' && e.hostname && /ingress domain/.test(choice.reason))) say('endpoint.type', choice.reason);
  }
  if (e.hostname && !DNS_NAME.test(e.hostname)) say('endpoint.hostname', 'A name in lower case, as api.demo.example.org.');
  if (e.address && !isIP(e.address)) say('endpoint.address', 'An IP address.');
  else if (type === 'NodePort' && !e.address && platform && !platform.nodeAddress && !ctx.config?.spec?.nodeAddress) say('endpoint.address', 'No node address was found: give the address people and nodes use, or set it for every cluster under Settings, Network.');
  if (type === 'NodePort' && e.port && (e.port < 30000 || e.port > 32767)) say('endpoint.port', 'From 30000 to 32767, the node ports of Kubernetes. Leave it empty for a free one.');
  if (type === 'NodePort' && e.port) {
    const other = (ctx.clusters ?? []).find(c => c.metadata.name !== ctx.existing?.metadata.name && (c.spec.endpoint?.port === e.port || c.status?.endpoint?.endsWith(`:${e.port}`)));
    if (other) say('endpoint.port', `${other.metadata.name} uses this port.`);
  }
  listProblems(say, 'endpoint.allowedCIDRs', e.allowedCIDRs);
}

/** Flags of the control plane that Cloister sets from other fields, or that keep clusters apart. */
const MANAGED_FLAGS = new Set(
  (
    '--etcd-servers --etcd-cafile --etcd-certfile --etcd-keyfile --etcd-prefix --secure-port --advertise-address --service-cluster-ip-range --client-ca-file --tls-cert-file ' +
    '--tls-private-key-file --authorization-mode --authorization-config --enable-admission-plugins --egress-selector-config-file --kubeconfig --insecure-port'
  ).split(' ')
);

function componentProblems(say: Say, field: string, c: ComponentSpec | undefined) {
  for (const a of c?.extraArgs ?? []) {
    if (!/^--[a-z][a-z0-9-]*=/.test(a)) say(`${field}.extraArgs`, `${a}: write it as --name=value.`);
    else if (MANAGED_FLAGS.has(a.split('=')[0])) say(`${field}.extraArgs`, `Cloister sets ${a.split('=')[0]} itself.`);
  }
  for (const kind of ['requests', 'limits'] as const)
    for (const [k, q] of Object.entries(c?.resources?.[kind] ?? {})) say(`${field}.resources`, quantityProblem(String(q)) && `${k}: ${quantityProblem(String(q))}`);
  for (const k of ['cpu', 'memory']) {
    const r = quantity(c?.resources?.requests?.[k]);
    const l = quantity(c?.resources?.limits?.[k]);
    if (r !== null && l !== null && r > l) say(`${field}.resources`, `${k}: the request is more than the limit.`);
  }
}

function controlPlaneProblems(say: Say, s: HostedClusterSpec) {
  const cp = s.controlPlane;
  if (cp?.replicas !== undefined && !(cp.replicas >= 1 && cp.replicas <= 5)) say('controlPlane.replicas', 'From 1 to 5.');
  for (const k of ['apiServer', 'controllerManager', 'scheduler'] as const) componentProblems(say, `controlPlane.${k}`, cp?.[k]);
  for (const x of cp?.extraCertSANs ?? []) if (!isIP(x) && !DNS_NAME.test(x)) say('controlPlane.extraCertSANs', `${x} is neither a name nor an IP address.`);
  if (cp?.oidc) {
    if (!/^https:\/\/[^\s/]+/.test(cp.oidc.issuerURL ?? '')) say('controlPlane.oidc.issuerURL', 'An address that starts with https://.');
    if (!cp.oidc.clientID) say('controlPlane.oidc.clientID', 'Fill this in: the client your identity provider knows this cluster as.');
  }
  const e = s.etcd;
  if (e?.replicas !== undefined && ![1, 3, 5].includes(e.replicas)) say('etcd.replicas', '1, 3 or 5: etcd needs a majority.');
  if (e?.size !== undefined) say('etcd.size', quantityProblem(e.size) ?? ((quantity(e.size) ?? 0) < 2 ** 30 ? 'At least 1Gi.' : null));
  componentProblems(say, 'etcd', e);
  const sn = e?.snapshots;
  if (sn?.enabled) {
    if (sn.schedule) say('etcd.snapshots.schedule', scheduleProblem(sn.schedule));
    if (sn.keep !== undefined && !(sn.keep >= 1 && sn.keep <= 100)) say('etcd.snapshots.keep', 'From 1 to 100.');
    if (sn.size !== undefined) say('etcd.snapshots.size', quantityProblem(sn.size));
  }
}

function subjectProblem(x: Subject): string | null {
  if (!x.name) return 'Name the user, group or service account.';
  return x.kind === 'ServiceAccount' && !x.namespace ? `The service account ${x.name} needs its namespace.` : null;
}

/** What the pools take together, per field of the quota. */
export function poolsTotal(pools: NodePool[], providers: NodeProvider[]): Footprint & { nodes: number } {
  const sum = { cpu: 0, memory: 0, storage: 0, nodes: 0 };
  for (const p of pools) {
    const n = mostNodes(p);
    sum.nodes += n;
    const need = nodeNeeds(providers.find(x => x.metadata.name === p.spec.provider), p.spec.parameters);
    if (!need) continue;
    const f = times(need, n);
    sum.cpu += f.cpu;
    sum.memory += f.memory;
    sum.storage += f.storage;
  }
  return sum;
}

/** What spec.addons.maxLoadBalancers is when left out (the CRD's default). */
export const DEFAULT_MAX_LOAD_BALANCERS = 10;

function isolationProblems(say: Say, s: HostedClusterSpec, pools: NodePool[], ctx: ClusterContext) {
  const i = s.isolation;
  listProblems(say, 'isolation.blockedCIDRs', i?.blockedCIDRs);
  listProblems(say, 'isolation.allowedCIDRs', i?.allowedCIDRs);
  for (const x of i?.allowedCIDRs ?? []) {
    const range = isIP(x) ? `${x}/${x.includes(':') ? 128 : 32}` : x;
    const hit = firstOverlap(range, managementRanges(ctx.config));
    if (hit) say('isolation.allowedCIDRs', `${x} reaches into ${hit}, a network of this cluster, which is always blocked.`);
  }
  for (const n of i?.allowedNetworks ?? []) say('isolation.allowedNetworks', networkNameProblem(n));
  for (const n of i?.allowedRuntimeClasses ?? []) say('isolation.allowedRuntimeClasses', runtimeClassNameProblem(n));
  const q = i?.quota;
  if (!q) return;
  const total = poolsTotal(pools, ctx.providers ?? []);
  for (const k of ['cpu', 'memory', 'storage'] as const) {
    if (q[k] === undefined) continue;
    const bad = quantityProblem(String(q[k]));
    const cap = quantity(q[k]);
    if (bad) say(`isolation.quota.${k}`, bad);
    else if (cap !== null && total[k] > cap) say(`isolation.quota.${k}`, `The pools ask for ${k === 'cpu' ? count(Math.ceil(total.cpu), 'CPU') : bytes(total[k])}: some nodes would never start.`);
  }
  if (q.nodes !== undefined && (!Number.isInteger(q.nodes) || q.nodes < 0)) say('isolation.quota.nodes', 'A whole number.');
  else if (q.nodes !== undefined && total.nodes > q.nodes) say('isolation.quota.nodes', `The pools ask for ${count(total.nodes, 'node')}.`);
}

/** What a cluster keeps as it was made: nodes know the address, volumes and etcd's membership cannot be changed in place. */
const FIXED: [path: string, text: string, fallback?: unknown][] = [
  ['networking.podCIDR', 'The networks of a cluster cannot change.', NETWORK_DEFAULTS.podCIDR],
  ['networking.serviceCIDR', 'The networks of a cluster cannot change.', NETWORK_DEFAULTS.serviceCIDR],
  ['networking.dnsDomain', 'The domain of a cluster cannot change.', NETWORK_DEFAULTS.dnsDomain],
  ['networking.cni', 'The network plugin of a running cluster cannot change.', NETWORK_DEFAULTS.cni],
  ['endpoint.type', 'The nodes know the API by its address: it cannot change.', 'NodePort'],
  ['endpoint.address', 'The nodes know the API by its address: it cannot change.'],
  ['endpoint.hostname', 'The nodes know the API by its address: it cannot change.'],
  ['endpoint.port', 'The nodes know the API by its port: it cannot change.', 0],
  ['etcd.replicas', 'The number of etcd members cannot change.', 1],
  ['etcd.size', 'The volumes of etcd keep the size they were made with.', '4Gi'],
  ['etcd.storageClassName', 'The volumes of etcd keep the class they were made with.'],
  ['infrastructureProvider', 'The infrastructure provider cannot change.'],
];

function fixedProblems(say: Say, s: HostedClusterSpec, was: HostedClusterSpec) {
  for (const [path, text, fallback] of FIXED) {
    const at = path.split('.');
    if ((getAt(s, at) ?? fallback) !== (getAt(was, at) ?? fallback)) say(path, text);
  }
}

/** Every problem of a cluster's spec; fields are dotted paths below spec, or metadata.name. */
export function clusterProblems(d: ClusterDraft, ctx: ClusterContext = {}): FieldProblem[] {
  const s = d.cluster.spec;
  const out: FieldProblem[] = [];
  const say: Say = (field, text, warn) => {
    if (text && !out.some(x => x.field === field && x.text === text)) out.push({ field, text, ...(warn ? { warn: true } : {}) });
  };
  const name = d.cluster.metadata.name;
  if (!ctx.existing) {
    say('metadata.name', clusterNameProblem(name, (ctx.clusters ?? []).map(c => c.metadata.name)));
    const ns = [cpNamespace(name), nodesNamespace(name)].find(n => ctx.namespaces?.includes(n));
    if (name && ns) say('metadata.name', `The namespace ${ns} exists already and will be used. If it is left from another cluster, delete it first.`, true);
  }
  if (!/^v1\.\d+\.\d+$/.test(s.kubernetesVersion ?? '')) say('kubernetesVersion', s.kubernetesVersion ? 'Write it as v1.34.2.' : 'Choose a Kubernetes version.');
  else if (ctx.existing && compareVersions(s.kubernetesVersion, ctx.existing.spec.kubernetesVersion) < 0) say('kubernetesVersion', 'A control plane never goes back to an older version.');
  else if (!ctx.existing && offeredVersions(ctx.config).length && !offeredVersions(ctx.config).includes(s.kubernetesVersion)) say('kubernetesVersion', 'Cloister was not tested with this version.', true);
  if ((s.displayName ?? '').length > 80) say('displayName', 'At most 80 characters.');
  if ((s.description ?? '').length > 500) say('description', 'At most 500 characters.');
  if (ctx.existing) fixedProblems(say, s, ctx.existing.spec);
  controlPlaneProblems(say, s);
  endpointProblems(say, s, d.pools, ctx);
  if (!ctx.existing) networkProblems(say, s, d.pools, ctx);
  isolationProblems(say, s, d.pools, ctx);
  for (const who of ['admins', 'viewers'] as const) for (const x of s.access?.[who] ?? []) say(`access.${who}`, subjectProblem(x));
  // The switch may be turned on before the name is typed: a cluster named as Headlamp names this one is never listed.
  if (!ctx.existing && s.access?.listInHeadlamp && name && name === ctx.config?.status?.headlamp?.clusterName) say('access.listInHeadlamp', headlampBlock(name, ctx.config));
  for (const m of s.addons?.manifests ?? []) if (!DNS_NAME.test(m.configMapName ?? '')) say('addons.manifests', m.configMapName ? `${m.configMapName} is not the name of a ConfigMap.` : 'Name the ConfigMap.');
  const lbs = s.addons?.maxLoadBalancers;
  if (lbs !== undefined && (!Number.isInteger(lbs) || lbs < 0)) say('addons.maxLoadBalancers', 'Zero or more.');
  if (s.addons?.loadBalancer && d.pools.length && !d.pools.some(p => ctx.providers?.find(x => x.metadata.name === p.spec.provider)?.spec.driver === 'vm')) say('addons.loadBalancer', 'It publishes Services through virtual machine nodes: no pool has them yet.', true);
  return out;
}

/** The problems of every pool of the draft, by position. */
export function draftPoolProblems(d: ClusterDraft, ctx: ClusterContext): FieldProblem[][] {
  return d.pools.map((p, i) =>
    poolProblems(p, { cluster: d.cluster, provider: ctx.providers?.find(x => x.metadata.name === p.spec.provider), taken: d.pools.filter((_, j) => j !== i).map(x => x.metadata.name) })
  );
}

/** The first thing that stops the creation, in one sentence; null when nothing does. */
export function firstBlocker(d: ClusterDraft, ctx: ClusterContext): string | null {
  const c = blocking(clusterProblems(d, ctx))[0];
  if (c) return c.text;
  for (const [i, list] of draftPoolProblems(d, ctx).entries()) {
    const p = blocking(list)[0];
    if (p) return `Pool ${d.pools[i].metadata.name || i + 1}: ${p.text}`;
  }
  return null;
}

/* ------------------------------------------------------------ isolation */

/** The private networks of RFC 1918: a LAN is in one of them. */
export const PRIVATE_RANGES = ['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16'];

/** Whether nodes that run here are kept from every private network. */
export const lanClosed = (s: HostedClusterSpec) => PRIVATE_RANGES.every(r => s.isolation?.blockedCIDRs?.includes(r));

/** Closes the private networks to the nodes, or opens them again; other blocked networks stay. */
export function withLan(s: HostedClusterSpec, closed: boolean): HostedClusterSpec {
  const others = (s.isolation?.blockedCIDRs ?? []).filter(x => !PRIVATE_RANGES.includes(x));
  const blocked = closed ? [...PRIVATE_RANGES, ...others] : others;
  const rest = without(s.isolation, 'blockedCIDRs');
  // Exceptions mean nothing without a blocked network.
  const isolation = blocked.length ? { ...rest, blockedCIDRs: blocked } : without(rest, 'allowedCIDRs');
  return Object.keys(isolation).length ? { ...s, isolation } : without(s, 'isolation');
}

/** The pools whose nodes this cluster's network policies do not bind, and what limits them instead: one sentence each for physical and for other machines. */
export function outsideWords(pools: NodePool[], providers: NodeProvider[]): { physical: string | null; elsewhere: string | null } {
  const named = (level: IsolationLevel) => pools.filter(p => poolLevel(p, providers) === level).map(p => p.metadata.name || 'without a name');
  const who = (names: string[], all: string) => (names.length === pools.length ? all : `The nodes of ${listWords(names)}`);
  const [physical, elsewhere] = [named('Machine'), named('External')];
  return {
    physical: physical.length ? `${who(physical, 'Physical nodes')} stand on your own network: only its firewalls limit them. They reach what any machine there reaches, also the addresses of this cluster's nodes.` : null,
    elsewhere: elsewhere.length ? `${who(elsewhere, 'These nodes')} run in another place: the network there decides what they reach.` : null,
  };
}

/** What the nodes reach beside their own cluster, as it is. */
function reachWords(s: HostedClusterSpec, engine: string, who: string): string {
  const blocked = s.isolation?.blockedCIDRs ?? [];
  if (lanClosed(s)) return `${who} reach their own API server, DNS and the internet, not this cluster or your local network (${engine} enforces it).`;
  return `${who} reach their own API server, DNS, the internet and your local network${blocked.length ? ` without ${listWords(blocked)}` : ''}, not this cluster (${engine} enforces it).`;
}

export interface IsolationVerdict {
  tone: 'ok' | 'warn' | 'err';
  title: string;
  points: string[];
}

/** How well the new cluster is kept apart from this one, with what would make it better. */
export function isolationVerdict(d: ClusterDraft, providers: NodeProvider[], platform: PlatformStatus | undefined): IsolationVerdict {
  const used = providers.filter(p => d.pools.some(x => x.spec.provider === p.metadata.name));
  const level = weakest(used.map(p => p.spec.isolation.level));
  const i = d.cluster.spec.isolation;
  const outside = outsidePools(d.pools, providers);
  const inside = !outside.all;
  const { physical, elsewhere } = outsideWords(d.pools, providers);
  const gaps: string[] = [];
  if (level === 'SharedKernel') gaps.push(`${listWords(used.filter(p => p.spec.isolation.level === 'SharedKernel').map(p => p.spec.displayName))}: the nodes share this cluster's kernel. Use it only for people you trust.`);
  if (inside && i?.networkPolicies === false) gaps.push('Network isolation is off: nodes can reach the pods and Services of this cluster.');
  else if (inside && platform && !platform.networkPolicyEngine) gaps.push('This cluster has no engine that enforces network policies (Calico, Cilium): the nodes are not kept from its network.');
  if (physical) gaps.push(physical);
  const good = [
    'Keys and etcd of its own, in a namespace apart from the nodes.',
    ...(level && level !== 'SharedKernel' ? [LEVEL_MEANING[level]] : []),
    ...(inside && i?.networkPolicies !== false && platform?.networkPolicyEngine ? [reachWords(d.cluster.spec, platform.networkPolicyEngine, outside.pools.length ? 'Nodes that run here' : 'Nodes')] : []),
    ...(elsewhere ? [elsewhere] : []),
    ...(i?.quota && Object.keys(i.quota).length ? ['A quota caps what its nodes take here.'] : []),
  ];
  const tone = i?.networkPolicies === false && inside ? 'err' : gaps.length ? 'warn' : 'ok';
  return { tone, title: tone === 'ok' ? 'Well isolated' : tone === 'warn' ? 'Isolated, with a gap' : 'Not isolated on the network', points: [...gaps, ...good] };
}

/** What the new cluster takes here in all: control plane, etcd and the nodes wanted now. */
export function draftFootprint(d: ClusterDraft, providers: NodeProvider[]): { controlPlane: Footprint; nodes: Footprint } {
  const nodes = d.pools.reduce<Footprint>(
    (sum, p) => {
      const need = nodeNeeds(providers.find(x => x.metadata.name === p.spec.provider), p.spec.parameters);
      const f = need ? times(need, p.spec.replicas ?? 1) : null;
      return f ? { cpu: sum.cpu + f.cpu, memory: sum.memory + f.memory, storage: sum.storage + f.storage } : sum;
    },
    { cpu: 0, memory: 0, storage: 0 }
  );
  return { controlPlane: controlPlaneFootprint(d.cluster.spec), nodes };
}

/** A copy without undefined values and empty groups: what is sent and shown as YAML. */
export function tidy<T>(v: T): T {
  if (Array.isArray(v)) return v.map(tidy) as unknown as T;
  if (!v || typeof v !== 'object') return v;
  const out: Record<string, unknown> = {};
  for (const [k, x] of Object.entries(v)) {
    const y = tidy(x);
    if (y === undefined || (Array.isArray(y) && !y.length)) continue;
    // An empty group says nothing, except where its presence does (metadata, spec).
    if (y && typeof y === 'object' && !Array.isArray(y) && !Object.keys(y).length && k !== 'metadata' && k !== 'spec') continue;
    out[k] = y;
  }
  return out as T;
}
