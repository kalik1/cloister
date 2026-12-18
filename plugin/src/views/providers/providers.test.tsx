vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../../testing/headlamp'));

import { createTheme, ThemeProvider } from '@mui/material/styles';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter, Route } from 'react-router-dom';
import { CloisterContext, CloisterData } from '../../api/context';
import { fixtureData } from '../../api/fixtureData';
import { PROVIDERS } from '../../model/fixtures';
import { parseProvider, STARTERS } from '../../model/schemaFormProvider';
import { ROUTE_PATH, useNav } from '../../shell/nav';
import { SettingsProvider } from '../../shell/settings';
import { forgetAnswers } from '../../testing/headlamp';
import { RenderOptions, renderView } from '../../testing/render';
import { DialogHost } from '../../ui/dialogs';
import ProvidersView from '.';

// A whole page is drawn each time: seconds on a busy machine.
vi.setConfig({ testTimeout: 30_000 });

function At() {
  const nav = useNav();
  return <ProvidersView a={nav.a} b={nav.b} c={nav.c} query={nav.query} />;
}
const open = (path = '', o: RenderOptions = {}) => renderView(<At />, { at: `/cloister/providers${path}`, ...o });

beforeEach(() => {
  forgetAnswers();
  window.localStorage.clear();
});

it('shows every provider, and what one misses', () => {
  open();
  for (const n of ['Virtual machines', 'Pods', 'Physical machines']) expect(screen.getAllByText(n).length).toBeGreaterThan(0);
  expect(document.body.textContent).toMatch(/boot server/);
});

it("shows a provider's requirements, its form and the pools that use it", () => {
  open('/provider/vm');
  expect(screen.getByRole('heading', { level: 1, name: 'Virtual machines' })).toBeTruthy();
  expect(document.body.textContent).toContain('KubeVirt runs the virtual machines.');
  expect(screen.getAllByRole('link', { name: /workers/ }).length).toBeGreaterThan(0);
});

it('says that a provider is not there', () => {
  open('/provider/gone');
  expect(document.body.textContent).toMatch(/gone/);
});

it.each(STARTERS.map(s => [s.id, s] as const))('previews the starter %s', async (_id, s) => {
  open('/new');
  fireEvent.change(screen.getByRole('textbox', { name: /YAML/ }), { target: { value: s.yaml } });
  fireEvent.click(screen.getByRole('button', { name: /Review/ }));
  expect((await screen.findByRole('dialog')).textContent).toContain('kind: NodeProvider');
});

it('explains YAML that is not a provider', () => {
  open('/new');
  fireEvent.change(screen.getByRole('textbox', { name: /YAML/ }), { target: { value: 'kind: Pod' } });
  expect(screen.getByRole('button', { name: /Review/ }).hasAttribute('disabled')).toBe(true);
  expect(document.body.textContent).toMatch(/NodeProvider/);
});

describe('editing a provider that somebody else changes meanwhile', () => {
  // The same page on new data, as a poll brings it: renderView cannot draw again.
  const page = (data: CloisterData) => (
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter initialEntries={['/cloister/providers/new?edit=aws']}>
        <SettingsProvider>
          <CloisterContext.Provider value={data}>
            <Route path={ROUTE_PATH}>
              <At />
            </Route>
            <DialogHost />
          </CloisterContext.Provider>
        </SettingsProvider>
      </MemoryRouter>
    </ThemeProvider>
  );
  const aws = { ...parseProvider(STARTERS.find(s => s.id === 'aws')!.yaml).provider!, metadata: { name: 'aws', uid: 'uid-aws', resourceVersion: '5' } };

  it('sends only what was edited here: their change is not undone', async () => {
    const { rerender } = render(page(fixtureData({ providers: [...PROVIDERS, aws] })));
    const text = screen.getByRole('textbox', { name: /YAML/ }) as HTMLTextAreaElement;
    fireEvent.change(text, { target: { value: text.value.replace(/^ {2}displayName: .*$/m, '  displayName: AWS') } });
    // Meanwhile somebody turns the provider off.
    const off = { ...aws, metadata: { ...aws.metadata, resourceVersion: '6' }, spec: { ...aws.spec, enabled: false } };
    rerender(page(fixtureData({ providers: [...PROVIDERS, off] })));
    expect(screen.getByText('Somebody changed this provider while you were editing')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /Review/ }));
    const change = (await screen.findByLabelText('Change as YAML')).textContent ?? '';
    expect(change).toMatch(/\+ +displayName: AWS/);
    expect(change).not.toMatch(/enabled/);
  });
});
