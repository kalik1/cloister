/*
 * Where nodes can run: the providers as cards to choose from, each with
 * what separates its nodes from this cluster in plain words, and, when one
 * cannot be used, why and where to fix it.
 */

import { Icon } from '@iconify/react';
import Box from '@mui/material/Box';
import React from 'react';
import { CloisterData, useCloister } from '../../api/context';
import { ICONS } from '../../icons.generated';
import { LEVEL_MEANING, LEVEL_WORDS } from '../../model/isolation';
import { Tone } from '../../model/phase';
import { providerRefusal } from '../../model/poolSpec';
import { HostedCluster, IsolationLevel, NodeProvider } from '../../model/types';
import { hrefFor, k4allAddonUrl, providerHref } from '../../shell/nav';
import { Empty, LinkAction, RLink } from '../../ui/kit';
import { Chip } from '../../ui/Mark';
import { useTokens } from '../../ui/useTokens';

const FALLBACK: Record<string, string> = { vm: 'mdi:monitor', pod: 'mdi:cube-outline', metal: 'mdi:server' };
const known = (name: string) => name in ICONS;

/** A provider's icon: a picture of its own, an mdi icon the plugin carries, else one for its kind. */
export function ProviderIcon({ provider, size = 24 }: { provider: NodeProvider | undefined; size?: number }) {
  const t = useTokens();
  const icon = provider?.spec.icon ?? '';
  if (icon.startsWith('data:image/')) return <img src={icon} alt="" width={size} height={size} style={{ flex: 'none' }} />;
  const name = icon.replace(/^mdi[:-]/, '');
  // An icon the plugin does not carry would be fetched from the internet: an air-gapped cluster shows nothing then.
  const use = known(name) ? `mdi:${name}` : FALLBACK[provider?.spec.driver ?? ''] ?? (provider?.spec.type === 'ClusterAPI' ? 'mdi:cloud-outline' : 'mdi:puzzle-outline');
  return <Icon icon={use} width={size} style={{ color: t.muted, flex: 'none' }} aria-hidden />;
}

export const levelTone = (l: IsolationLevel | undefined): Tone => (l === 'SharedKernel' ? 'warn' : l ? 'ok' : 'idle');

export function LevelChip({ level }: { level: IsolationLevel | undefined }) {
  if (!level) return <Chip tone="idle">Not known</Chip>;
  return (
    <Chip tone={levelTone(level)} title={LEVEL_MEANING[level]}>
      {LEVEL_WORDS[level]}
    </Chip>
  );
}

/** Where to go to make a provider work; null when nothing in the console does it. */
export function providerFix(p: NodeProvider, v: Pick<CloisterData, 'capabilities' | 'config'>): { label: string; to: string } | null {
  if (p.spec.enabled === false) return { label: 'Turn it on', to: providerHref(p.metadata.name) };
  if (p.status?.ready !== false) return null;
  if (p.spec.driver === 'metal' && !v.config?.spec?.metal?.enabled) return { label: 'Turn on the metal service', to: hrefFor('settings', 'metal') };
  const addon = p.spec.driver === 'vm' && v.capabilities.k4all ? k4allAddonUrl('features') : null;
  if (addon) return { label: 'Turn on virtual machines in k4all', to: addon };
  return { label: 'See what it needs', to: providerHref(p.metadata.name) };
}

const ORDER: Record<string, number> = { vm: 0, metal: 1, pod: 2 };
export const sortProviders = (list: NodeProvider[]) =>
  [...list].sort((a, b) => Number(a.spec.type !== 'BuiltIn') - Number(b.spec.type !== 'BuiltIn') || (ORDER[a.spec.driver ?? ''] ?? 9) - (ORDER[b.spec.driver ?? ''] ?? 9) || a.spec.displayName.localeCompare(b.spec.displayName));

/** The provider the new-cluster flow starts with: the safest one that works here. */
export const firstUsable = (list: NodeProvider[], cluster?: HostedCluster | null) => {
  const ok = sortProviders(list).filter(p => p.spec.type === 'BuiltIn' && !providerRefusal(p, cluster));
  return ok[0] ?? sortProviders(list).find(p => !providerRefusal(p, cluster));
};

/** Cards as radio buttons. `reasonFor` adds what only the caller knows. */
export function ProviderCards({ value, onChange, cluster, name }: { value: string | undefined; onChange: (p: NodeProvider) => void; cluster?: HostedCluster | null; name: string }) {
  const t = useTokens();
  const v = useCloister();
  const list = sortProviders(v.providers.items);
  if (!list.length && v.providers.loaded)
    return (
      <Empty icon="mdi:puzzle-outline" title="No place to run nodes" action={<LinkAction to={hrefFor('providers')}>Providers</LinkAction>}>
        Cloister normally brings three: virtual machines, pods and physical machines. They are missing, or your role cannot see them.
      </Empty>
    );
  return (
    <Box role="radiogroup" aria-label="Where the nodes run" sx={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(min(260px, 100%), 1fr))', gap: 1.5 }}>
      {list.map(p => {
        const on = value === p.metadata.name;
        const reason = providerRefusal(p, cluster);
        const fix = reason ? providerFix(p, v) : null;
        const id = `${name}-${p.metadata.name}`;
        return (
          <Box
            key={p.metadata.name}
            sx={{
              position: 'relative',
              border: `1px solid ${on ? t.accent : t.rule}`,
              boxShadow: on ? `inset 0 0 0 1px ${t.accent}` : 'none',
              borderRadius: `${t.radius.panel}px`,
              background: on ? t.selected : t.surface,
              p: 1.5,
              display: 'flex',
              flexDirection: 'column',
              gap: 0.75,
              '&:focus-within': { outline: `2px solid ${t.focus}`, outlineOffset: 2 },
            }}
          >
            <Box component="label" htmlFor={id} sx={{ display: 'flex', alignItems: 'center', gap: 1, cursor: reason ? 'not-allowed' : 'pointer', fontSize: t.type.section, fontWeight: 600, opacity: reason ? 0.75 : 1, '&::after': reason ? undefined : { content: '""', position: 'absolute', inset: 0 } }}>
              <input type="radio" id={id} name={name} checked={on} disabled={!!reason} onChange={() => onChange(p)} aria-describedby={`${id}-text`} style={{ accentColor: t.accent, colorScheme: t.dark ? 'dark' : 'light', width: 16, height: 16, margin: 0, flex: 'none' }} />
              <ProviderIcon provider={p} />
              {p.spec.displayName}
            </Box>
            <Box id={`${id}-text`} sx={{ display: 'flex', flexDirection: 'column', gap: 0.75, fontSize: t.type.small, flex: 1 }}>
              {p.spec.description && <Box>{p.spec.description}</Box>}
              <Box>
                <LevelChip level={p.spec.isolation?.level} />
              </Box>
              <Box sx={{ color: t.muted }}>{p.spec.isolation?.summary || LEVEL_MEANING[p.spec.isolation?.level]}</Box>
              {reason && (
                <Box sx={{ mt: 'auto', pt: 0.75, borderTop: `1px solid ${t.rule}`, position: 'relative', zIndex: 1 }}>
                  {reason} {fix && <RLink to={fix.to}>{fix.label}</RLink>}
                </Box>
              )}
            </Box>
          </Box>
        );
      })}
    </Box>
  );
}
