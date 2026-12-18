/*
 * What separates a hosted cluster from this one, layer by layer, said as
 * it is: a layer that is off or that nothing enforces is named, with what
 * to do. The plan (src/ui/Plan.tsx) draws its wall from the same facts.
 */

import { listWords } from './format';
import { Tone } from './phase';
import { condition, HostedCluster, IsolationLevel, NodePool, NodeProvider, PlatformStatus } from './types';

/** Strongest first; External stands apart (the node is not here at all). */
export const LEVELS: IsolationLevel[] = ['External', 'Machine', 'VirtualMachine', 'SharedKernel'];

export const LEVEL_WORDS: Record<IsolationLevel, string> = {
  Machine: 'Own machines',
  VirtualMachine: 'Virtual machines',
  SharedKernel: 'Shared kernel',
  External: 'Outside this cluster',
};

/** What each level means, in one sentence. */
export const LEVEL_MEANING: Record<IsolationLevel, string> = {
  Machine: 'Each node is a physical machine of its own. Nothing of it runs here.',
  VirtualMachine: 'Each node has its own kernel, in a virtual machine. To get out, an attacker must break the hypervisor.',
  SharedKernel: "The nodes are pods in a user namespace: root inside is nobody outside, but they share this cluster's kernel. A kernel flaw would open the wall.",
  External: 'The nodes run in another place, such as a cloud. Only their connection reaches this cluster.',
};

/** The weakest of several levels; null without any (no pools: no level holds yet). */
export const weakest = (levels: IsolationLevel[]): IsolationLevel | null => levels.reduce<IsolationLevel | null>((a, b) => (a === null || LEVELS.indexOf(b) > LEVELS.indexOf(a) ? b : a), null);

const BUILT_IN_LEVEL: Record<string, IsolationLevel> = { vm: 'VirtualMachine', pod: 'SharedKernel', metal: 'Machine' };

export function poolLevel(p: NodePool, providers: NodeProvider[]): IsolationLevel | null {
  return providers.find(x => x.metadata.name === p.spec.provider)?.spec.isolation.level ?? BUILT_IN_LEVEL[p.spec.provider] ?? null;
}

/** The cluster's level: the operator's, else the weakest of its pools'. */
export function clusterLevel(c: HostedCluster, pools: NodePool[], providers: NodeProvider[]): IsolationLevel | null {
  return c.status?.isolation ?? weakest(pools.map(p => poolLevel(p, providers)).filter((l): l is IsolationLevel => !!l));
}

/** The weakest level is the virtual machine, yet not every node is one: say both. */
const MIXED_KERNELS = 'Some nodes are virtual machines of this cluster: to get out, an attacker must break the hypervisor. The others are machines of their own.';

/** The pools whose nodes do not run here: the network policies of this cluster do not bind them. */
export function outsidePools(pools: NodePool[], providers: NodeProvider[]): { pools: string[]; all: boolean } {
  const names = pools.filter(p => ['Machine', 'External'].includes(poolLevel(p, providers) ?? '')).map(p => p.metadata.name);
  return { pools: names, all: names.length > 0 && names.length === pools.length };
}

/** Whether the network wall stands: policies on, and something here enforces them. null: not known yet. */
export function networkWall(c: HostedCluster, platform: PlatformStatus | undefined): boolean | null {
  if (c.spec.isolation?.networkPolicies === false) return false;
  if (platform && !platform.networkPolicyEngine) return false;
  const cond = condition(c, 'Isolated');
  if (cond?.status === 'True') return true;
  if (cond?.status === 'False') return false;
  return platform ? true : null;
}

/** The reason of the condition Isolated while a pool uses a network the policies do not bind: a fact about a choice, not a fault. */
export const OTHER_NETWORK = 'OtherNetwork';

export interface Layer {
  id: 'kernel' | 'keys' | 'network' | 'other-network' | 'outside' | 'reach' | 'allowed' | 'quota' | 'identity';
  tone: Tone;
  title: string;
  text: string;
  /** What to do, when something is missing. */
  fix?: string;
}

export function layers(c: HostedCluster, pools: NodePool[], providers: NodeProvider[], platform: PlatformStatus | undefined): Layer[] {
  const out: Layer[] = [];
  const iso = c.spec.isolation ?? {};
  const level = clusterLevel(c, pools, providers);
  const outside = outsidePools(pools, providers);
  const shared = pools.filter(p => poolLevel(p, providers) === 'SharedKernel').map(p => p.metadata.name);
  if (!level) out.push({ id: 'kernel', tone: 'idle', title: 'No nodes yet', text: 'The kind of the first node pool decides what separates its nodes from this cluster.' });
  else if (level === 'SharedKernel')
    out.push({
      id: 'kernel',
      tone: 'warn',
      title: "Some nodes share this cluster's kernel",
      text: `${shared.length ? `${shared.length === 1 ? 'Pool' : 'Pools'} ${listWords(shared)}: ` : ''}${LEVEL_MEANING.SharedKernel}`,
      fix: 'For people you do not trust, use virtual machines or physical machines as nodes.',
    });
  else out.push({ id: 'kernel', tone: 'ok', title: level === 'External' ? 'The nodes are not here' : 'Every node has its own kernel', text: level === 'VirtualMachine' && outside.pools.length ? MIXED_KERNELS : LEVEL_MEANING[level] });

  out.push({
    id: 'keys',
    tone: 'ok',
    title: 'The keys are in another namespace than the nodes',
    text: "The control plane, its certificates and its own etcd run apart from the nodes. Getting out of a node does not lead to the cluster's keys, or to another cluster's data.",
  });

  const isolated = condition(c, 'Isolated');
  if (iso.networkPolicies === false)
    out.push({
      id: 'network',
      tone: 'err',
      title: 'Nothing limits where the nodes connect to',
      text: 'Network policies are turned off for this cluster: its nodes reach every pod, Service and machine this cluster reaches. The control plane stays closed.',
      fix: 'Turn on network policies in its isolation settings.',
    });
  else if (platform && !platform.networkPolicyEngine)
    out.push({
      id: 'network',
      tone: 'err',
      title: 'Network policies are written, but nothing enforces them',
      text: "This cluster's pod network does not enforce policies, so the nodes are not kept from its pods and Services.",
      fix: 'Use a pod network that enforces them, such as Calico or Cilium.',
    });
  else if (isolated?.status === 'False' && isolated.reason !== OTHER_NETWORK) out.push({ id: 'network', tone: 'warn', title: 'The network is not closed yet', text: isolated.message || 'Cloister has not put every network policy in place yet.' });
  else if (!outside.all)
    out.push({
      id: 'network',
      tone: platform || isolated?.status === 'True' ? 'ok' : 'idle',
      title: platform?.networkPolicyEngine ? `${platform.networkPolicyEngine} keeps the nodes inside their wall` : 'Network policies keep the nodes inside their wall',
      text: 'Nodes reach their own API server, DNS, each other and the internet. They do not reach the pods, Services and machines of this cluster, nor other hosted clusters.',
    });

  // A choice somebody made, with its price: the policies hold on the pod network, not on this one.
  if (isolated?.status === 'False' && isolated.reason === OTHER_NETWORK)
    out.push({
      id: 'other-network',
      tone: 'warn',
      title: 'Some nodes are on a network that the policies do not bind',
      text: isolated.message || 'A pool puts its nodes on another network than the pod network. There they reach whatever that network reaches.',
      fix: 'If that is not meant, take the network out of the pool, then out of the allowed networks in its isolation settings.',
    });

  if (outside.pools.length)
    out.push({
      id: 'outside',
      tone: 'idle',
      title: `${outside.all ? 'Its nodes stand' : `The nodes of ${listWords(outside.pools)} stand`} on your own network`,
      text: "The network policies of this cluster do not bind them: they reach what any machine on their network reaches, also the addresses of this cluster's nodes. They hold no key to this cluster.",
      fix: 'Put them in a network of their own, and let the firewall there decide what they reach.',
    });

  const blocked = iso.blockedCIDRs ?? [];
  if (iso.networkPolicies !== false && !outside.all)
    out.push(
      blocked.length
        ? { id: 'reach', tone: 'ok', title: `${blocked.length === 1 ? 'One more network is' : `${blocked.length} more networks are`} closed to the nodes`, text: `${listWords(blocked)}${iso.allowedCIDRs?.length ? `, except ${listWords(iso.allowedCIDRs)}` : ''}.` }
        : {
            id: 'reach',
            tone: 'idle',
            title: 'The nodes reach your local network',
            text: "Only this cluster's own addresses are closed. Other machines of your network (storage, routers, other servers) can be reached from the nodes.",
            fix: 'Add those networks to the blocked ones in its isolation settings.',
          }
    );

  const more = [
    iso.allowedNetworks?.length ? `the ${iso.allowedNetworks.length === 1 ? 'network' : 'networks'} ${listWords(iso.allowedNetworks)} for node VMs (network policies do not bind a node there)` : '',
    iso.allowedRuntimeClasses?.length ? `the runtime ${iso.allowedRuntimeClasses.length === 1 ? 'class' : 'classes'} ${listWords(iso.allowedRuntimeClasses)} for node pods` : '',
  ].filter(Boolean);
  if (more.length) out.push({ id: 'allowed', tone: 'idle', title: 'Its pools may choose more than the defaults', text: `Who manages its pools can use ${more.join(', and ')}.` });

  const q = iso.quota;
  const caps = [q?.cpu && `${q.cpu} CPUs`, q?.memory && `${q.memory} of memory`, q?.storage && `${q.storage} of storage`, q?.nodes !== undefined && q?.nodes !== null && `${q.nodes} nodes`].filter((x): x is string => !!x);
  // Physical machines and those of a cloud take nothing here.
  if (!outside.all)
    out.push(
    caps.length
      ? { id: 'quota', tone: 'ok', title: 'It cannot take more than its share', text: `Its nodes get at most ${listWords(caps)} here, whatever its pools ask for.` }
      : { id: 'quota', tone: 'idle', title: 'No limit on what it may take', text: 'A pool that grows can use all the free capacity of this cluster.', fix: 'Set a quota in its isolation settings.' }
  );
  out.push({ id: 'identity', tone: 'ok', title: 'No identity of this cluster inside', text: 'Neither the control plane nor the nodes carry a token of this cluster: what runs inside cannot speak to its API.' });
  return out;
}

/** One sentence for the band: what separates it, or the worst thing missing; and your network, when it stays open to the nodes. */
export function isolationSentence(ls: Layer[], level: IsolationLevel | null): string {
  const bad = ls.find(l => l.tone === 'err') ?? ls.find(l => l.tone === 'warn');
  if (bad) return `${bad.title}.`;
  if (!level) return 'It has no nodes yet, so nothing can reach out of it.';
  const out = ls.find(l => l.id === 'outside');
  if (out) return `${out.title}: only its firewalls limit them.`;
  return `The network between its nodes and this cluster is closed. ${ls.some(l => l.id === 'reach' && l.fix) ? 'Your local network is open to them.' : ''}`.trim();
}
