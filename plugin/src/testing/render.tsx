/* Renders a view of Cloister on fixtures: the data context, the settings, the router and the dialog host. */

import { createTheme, ThemeProvider } from '@mui/material/styles';
import { render } from '@testing-library/react';
import React from 'react';
import { MemoryRouter, Route } from 'react-router-dom';
import { CloisterContext, CloisterData } from '../api/context';
import { fixtureData } from '../api/fixtureData';
import { ROUTE_PATH } from '../shell/nav';
import { SettingsProvider } from '../shell/settings';
import { DialogHost } from '../ui/dialogs';

export interface RenderOptions {
  data?: CloisterData;
  /** The URL the view is at ("/cloister/clusters/demo"). */
  at?: string;
  dark?: boolean;
}

export function renderView(ui: React.ReactNode, { data = fixtureData(), at = '/cloister', dark = false }: RenderOptions = {}) {
  return render(
    <ThemeProvider theme={createTheme({ palette: { mode: dark ? 'dark' : 'light' } })}>
      <MemoryRouter initialEntries={[at]}>
        <SettingsProvider>
          <CloisterContext.Provider value={data}>
            <Route path={ROUTE_PATH}>{ui}</Route>
            <DialogHost />
          </CloisterContext.Provider>
        </SettingsProvider>
      </MemoryRouter>
    </ThemeProvider>
  );
}
