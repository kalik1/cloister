/* Turning a provider on and off, and removing one that was added. */

import { CloisterData } from '../../api/context';
import { count, listWords } from '../../model/format';
import { NodePool, NodeProvider } from '../../model/types';
import { previewChange } from '../../ui/ChangeDialog';

export const PROVIDER_REASON = 'Your role cannot change providers (cloister-admin)';

export const poolsOf = (v: Pick<CloisterData, 'pools'>, p: NodeProvider): NodePool[] => v.pools.items.filter(x => x.spec.provider === p.metadata.name);

const names = (pools: NodePool[]) => listWords(pools.slice(0, 6).map(x => `${x.spec.clusterName}/${x.metadata.name}`)) + (pools.length > 6 ? ' and more' : '');

export function setEnabled(v: CloisterData, p: NodeProvider, on: boolean) {
  const pools = poolsOf(v, p);
  return previewChange({
    title: `Turn ${on ? 'on' : 'off'} ${p.spec.displayName}`,
    op: 'update',
    before: p,
    after: { ...p, spec: { ...p.spec, enabled: on } },
    action: on ? 'Turn on' : 'Turn off',
    consequences: on
      ? ['New pools can use it.', ...(p.status?.ready === false ? ['It still misses something: pools wait until it is there.'] : [])]
      : ['New pools cannot use it.', pools.length ? `${count(pools.length, 'pool')} (${names(pools)}) ${pools.length === 1 ? 'keeps its nodes, but it is' : 'keep their nodes, but they are'} blocked: no scaling, no upgrade, no repair until you turn it on again.` : 'No pool uses it now.'],
  });
}

/** Why a provider cannot be deleted, or null. */
export function deleteReason(v: CloisterData, p: NodeProvider): string | null {
  if (v.permissions.manageProviders === false) return PROVIDER_REASON;
  if (p.spec.type === 'BuiltIn') return 'It comes with Cloister: turn it off instead';
  const pools = poolsOf(v, p);
  return pools.length ? `${count(pools.length, 'pool')} ${pools.length === 1 ? 'uses' : 'use'} it: delete ${pools.length === 1 ? 'it' : 'them'} first` : null;
}

export function deleteProvider(p: NodeProvider, onDone: () => void) {
  return previewChange({
    title: `Delete ${p.spec.displayName}`,
    op: 'delete',
    before: p,
    danger: true,
    action: 'Delete provider',
    typeToConfirm: p.metadata.name,
    consequences: ['New clusters and pools cannot use it. Its Cluster API provider stays installed.', 'You can add it again from its YAML.'],
    onDone,
  });
}
