vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../../testing/headlamp'));

import { fireEvent, screen } from '@testing-library/react';
import { STARTERS } from '../../model/schemaFormProvider';
import { useNav } from '../../shell/nav';
import { forgetAnswers } from '../../testing/headlamp';
import { RenderOptions, renderView } from '../../testing/render';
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
