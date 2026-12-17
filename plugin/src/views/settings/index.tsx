/* Settings: /cloister/settings/<defaults|network|metal|platform|engine|preferences|about>. */

import Box from '@mui/material/Box';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import React from 'react';
import { useCloister } from '../../api/context';
import { ListProblem, Loading } from '../../shell/Gate';
import { hrefFor, useNav, ViewProps } from '../../shell/nav';
import { Page } from '../../ui/kit';
import { useTokens } from '../../ui/useTokens';
import { AboutTab, EngineTab, PlatformTab, PreferencesTab } from './info';
import { DefaultsTab, MetalTab, NetworkTab } from './tabs';

const TABS: { id: string; label: string; body: () => React.ReactElement | null; config?: boolean }[] = [
  { id: 'defaults', label: 'Defaults', body: DefaultsTab, config: true },
  { id: 'network', label: 'Networks', body: NetworkTab, config: true },
  { id: 'metal', label: 'Physical machines', body: MetalTab, config: true },
  { id: 'platform', label: 'What is here', body: PlatformTab },
  { id: 'engine', label: 'Engine', body: EngineTab },
  { id: 'preferences', label: 'Your preferences', body: PreferencesTab },
  { id: 'about', label: 'About', body: AboutTab },
];

export default function SettingsView({ a }: ViewProps) {
  const t = useTokens();
  const v = useCloister();
  const nav = useNav();
  const tab = TABS.find(x => x.id === a) ?? TABS[0];
  const Body = tab.body;
  return (
    <Page title="Settings" maxWidth={1200}>
      <Tabs value={tab.id} onChange={(_e, x) => nav.push(hrefFor('settings', x))} variant="scrollable" aria-label="Settings" sx={{ borderBottom: `1px solid ${t.rule}`, minHeight: 40 }}>
        {TABS.map(x => (
          <Tab key={x.id} value={x.id} label={x.label} id={`settings-tab-${x.id}`} aria-controls="settings-panel" sx={{ textTransform: 'none', minHeight: 40, fontWeight: 600 }} />
        ))}
      </Tabs>
      <Box role="tabpanel" id="settings-panel" aria-labelledby={`settings-tab-${tab.id}`} sx={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
        {tab.config && !v.configs.loaded ? (
          <Loading label="Reading the settings…" />
        ) : tab.config && v.configs.error && !v.configs.missing ? (
          <ListProblem list={v.configs} what="Cloister's settings" />
        ) : (
          <Body key={tab.id} />
        )}
      </Box>
    </Page>
  );
}
