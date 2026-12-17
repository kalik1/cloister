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

/** Whether the network wall stands: policies on, and something here enforces them. null: not known yet. */
export function networkWall(c: HostedCluster, platform: PlatformStatus | undefined): boolean | null {
  if (c.spec.isolation?.networkPolicies === false) return false;
  if (platform && !platform.networkPolicyEngine) return false;
  const cond = condition(c, 'Isolated');
  if (cond?.status === 'True') return true;
  if (cond?.status === 'False') return false;
  return platform ? true : null;
}

export interface Layer {
  id: 'kernel' | 'keys' | 'network' | 'reach' | 'quota' | 'identity';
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
  else out.push({ id: 'kernel', tone: 'ok', title: level === 'External' ? 'The nodes are not here' : 'Every node has its own kernel', text: LEVEL_MEANING[level] });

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
      title: 'Nothing limits the network',
      text: 'Network policies are turned off for this cluster: its nodes reach every pod, Service and machine this cluster reaches.',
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
  else if (isolated?.status === 'False') out.push({ id: 'network', tone: 'warn', title: 'The network is not closed yet', text: isolated.message || 'Cloister has not put every network policy in place yet.' });
  else
    out.push({
      id: 'network',
      tone: platform || isolated?.status === 'True' ? 'ok' : 'idle',
      title: platform?.networkPolicyEngine ? `${platform.networkPolicyEngine} keeps the nodes inside their wall` : 'Network policies keep the nodes inside their wall',
      text: 'Nodes reach their own API server, DNS, each other and the internet. They do not reach the pods, Services and machines of this cluster, nor other hosted clusters.',
    });

  const blocked = iso.blockedCIDRs ?? [];
  if (iso.networkPolicies !== false)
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

  const q = iso.quota;
  const caps = [q?.cpu && `${q.cpu} CPUs`, q?.memory && `${q.memory} of memory`, q?.storage && `${q.storage} of storage`, q?.nodes !== undefined && q?.nodes !== null && `${q.nodes} nodes`].filter((x): x is string => !!x);
  out.push(
    caps.length
      ? { id: 'quota', tone: 'ok', title: 'It cannot take more than its share', text: `Its nodes get at most ${listWords(caps)} here, whatever its pools ask for.` }
      : { id: 'quota', tone: 'idle', title: 'No limit on what it may take', text: 'A pool that grows can use all the free capacity of this cluster.', fix: 'Set a quota in its isolation settings.' }
  );
  out.push({ id: 'identity', tone: 'ok', title: 'No identity of this cluster inside', text: 'Neither the control plane nor the nodes carry a token of this cluster: what runs inside cannot speak to its API.' });
  return out;
}

/** One sentence for the band: what separates it, or the worst thing missing. */
export function isolationSentence(ls: Layer[], level: IsolationLevel | null): string {
  const bad = ls.find(l => l.tone === 'err') ?? ls.find(l => l.tone === 'warn');
  if (bad) return `${bad.title}.`;
  if (!level) return 'It has no nodes yet, so nothing can reach out of it.';
  return {
    Machine: 'Its nodes are machines of their own, and the network between is closed.',
    VirtualMachine: 'Its nodes are virtual machines with their own kernels, and the network between is closed.',
    SharedKernel: "Its nodes share this cluster's kernel.",
    External: 'Its nodes run outside this cluster.',
  }[level];
}
