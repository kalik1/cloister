vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../../testing/headlamp'));

import { fireEvent, screen } from '@testing-library/react';
import { fixtureData, FORBIDDEN } from '../../api/fixtureData';
import { useNav } from '../../shell/nav';
import { forgetAnswers } from '../../testing/headlamp';
import { RenderOptions, renderView } from '../../testing/render';
import SettingsView from '.';

// A whole page is drawn each time: seconds on a busy machine.
vi.setConfig({ testTimeout: 30_000 });

function At() {
  const nav = useNav();
  return <SettingsView a={nav.a} b={nav.b} c={nav.c} query={nav.query} />;
}
const open = (path = '', o: RenderOptions = {}) => renderView(<At />, { at: `/cloister/settings${path}`, ...o });

beforeEach(() => {
  forgetAnswers();
  window.localStorage.clear();
});

it.each(['', '/network', '/metal', '/platform', '/engine', '/preferences', '/about'])('opens the tab %s, with and without a config', tab => {
  const { unmount } = open(tab);
  expect(screen.getByRole('tabpanel').textContent!.length).toBeGreaterThan(40);
  unmount();
  open(tab, { data: fixtureData({ configs: [] }) });
  expect(screen.getByRole('tabpanel').textContent!.length).toBeGreaterThan(40);
});

it('says what turning the metal service off does, before it does it', async () => {
  open('/metal');
  expect(screen.getByRole('button', { name: 'Review the change' }).hasAttribute('disabled')).toBe(true);
  fireEvent.click(screen.getByRole('checkbox', { name: /Run the metal service/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Review the change' }));
  expect((await screen.findByRole('dialog')).textContent).toContain('The boot server stops');
});

it('creates the config when there is none', async () => {
  open('/metal', { data: fixtureData({ configs: [] }) });
  fireEvent.click(screen.getByRole('checkbox', { name: /Run the metal service/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Review the change' }));
  const text = (await screen.findByRole('dialog')).textContent;
  expect(text).toContain('kind: CloisterConfig');
  expect(text).toContain('name: cloister');
});

it('refuses a domain that is not one', () => {
  open('/network');
  fireEvent.change(screen.getByRole('textbox', { name: /^Domain/ }), { target: { value: 'https://x' } });
  expect(screen.getAllByText(/A domain without https/).length).toBeGreaterThan(0);
});

it('keeps the preferences in the browser', () => {
  open('/preferences');
  fireEvent.click(screen.getByRole('checkbox', { name: /Kubernetes details/ }));
  expect(JSON.parse(window.localStorage.getItem('cloister.settings')!).details).toBe(true);
});

it('shows why a role cannot read the settings', () => {
  open('', { data: fixtureData({ configs: FORBIDDEN }) });
  expect(document.body.textContent).toMatch(/role/i);
});
