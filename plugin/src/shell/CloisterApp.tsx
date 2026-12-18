/*
 * The Cloister app: providers (settings, the lists), the top bar, the
 * current view from the view table (src/shell/routes.tsx), the activity
 * strip and the dialog host. Fills Headlamp's content area and scrolls
 * inside.
 */

import Box from '@mui/material/Box';
import React from 'react';
import { CloisterProvider, useCloister } from '../api/cloister';
import { useTaskResolver } from '../api/tasks';
import { DialogHost } from '../ui/dialogs';
import { FieldTheme } from '../ui/FieldTheme';
import { useTokens } from '../ui/useTokens';
import { ActivityStrip } from './ActivityStrip';
import { InstallGate } from './Gate';
import { useNav } from './nav';
import { VIEW_TABLE } from './routes';
import { SettingsProvider } from './settings';
import { TopBar } from './TopBar';

function Main() {
  const nav = useNav();
  const v = useCloister();
  useTaskResolver();
  if (v.install.status !== 'ready') return <InstallGate install={v.install} />;
  const def = VIEW_TABLE.find(d => d.view === nav.view) ?? VIEW_TABLE[0];
  const View = def.component;
  return <View key={`${def.view}/${nav.a ?? ''}`} a={nav.a} b={nav.b} c={nav.c} query={nav.query} />;
}

function Layout() {
  const t = useTokens();
  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%', minHeight: 480, background: t.sunken, color: t.text, fontSize: t.type.body }}>
      <TopBar />
      <Box component="main" sx={{ flex: 1, minHeight: 0, overflow: 'auto' }}>
        <Main />
      </Box>
      <ActivityStrip />
      <DialogHost />
    </Box>
  );
}

export function CloisterApp() {
  return (
    <FieldTheme>
      <SettingsProvider>
        <CloisterProvider>
          <Layout />
        </CloisterProvider>
      </SettingsProvider>
    </FieldTheme>
  );
}
