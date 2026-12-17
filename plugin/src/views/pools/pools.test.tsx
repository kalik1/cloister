vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../../testing/headlamp'));

import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { fixtureData, FORBIDDEN } from '../../api/fixtureData';
import { clearPermissionCache } from '../../api/permissions';
import { useNav } from '../../shell/nav';
import { answer, forgetAnswers, list } from '../../testing/headlamp';
import { RenderOptions, renderView } from '../../testing/render';
import PoolsView from '.';

// A whole page is drawn each time: seconds on a busy machine.
vi.setConfig({ testTimeout: 30_000 });

function At() {
  const nav = useNav();
  return <PoolsView a={nav.a} b={nav.b} c={nav.c} query={nav.query} />;
}
const open = (path = '', o: RenderOptions = {}) => renderView(<At />, { at: `/cloister/pools${path}`, ...o });

beforeEach(() => {
  forgetAnswers();
  clearPermissionCache();
  window.localStorage.clear();
  answer(/selfsubjectaccessreviews/, { status: { allowed: true } });
  answer(/\/events/, list('Event', []));
});

describe('the list of pools', () => {
  it('shows every pool with its cluster', () => {
    open();
    const table = screen.getByRole('table');
    expect(within(table).getAllByRole('link', { name: 'workers' })).toHaveLength(2);
  });

  it('says what to ask for when the role cannot read them', () => {
    open('', { data: fixtureData({ pools: FORBIDDEN }) });
    expect(document.body.textContent).toMatch(/role/i);
  });
});

describe("a pool's page", () => {
  it('lists its machines, and the message of the one in trouble', () => {
    open('/sandbox/pods');
    expect(screen.getByText(/The kubelet stopped posting its status/)).toBeTruthy();
  });

  it('previews a scale', async () => {
    open('/demo/workers');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Scale' }).hasAttribute('disabled')).toBe(false));
    fireEvent.click(screen.getByRole('button', { name: 'Scale' }));
    fireEvent.change(within(await screen.findByRole('dialog')).getByRole('spinbutton', { name: 'Nodes' }), { target: { value: '5' } });
    fireEvent.click(screen.getByRole('button', { name: 'Preview the change' }));
    expect((await screen.findByLabelText('Change as YAML')).textContent).toMatch(/\+ .*replicas: 5/);
  });

  it('asks for a machine to be replaced on the pool, never on the Machine', async () => {
    open('/demo/workers');
    const replace = (await screen.findAllByRole('button', { name: /^Replace/ }))[0];
    await waitFor(() => expect(replace.hasAttribute('disabled')).toBe(false));
    fireEvent.click(replace);
    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain('cloister.magesgate.com/replace-machine');
    expect(dialog.textContent).toMatch(/NodePool/);
  });

  it('says that a pool is not there', () => {
    open('/demo/gone');
    expect(screen.getByText('demo has no pool named gone')).toBeTruthy();
  });

  it('opens the editor, with nothing to save yet', () => {
    open('/demo/workers/edit');
    expect(screen.getByText(/Nothing changed yet/)).toBeTruthy();
  });
});

describe('a new pool', () => {
  it('is for the cluster in the address, and previews its object', async () => {
    open('/new?cluster=demo');
    fireEvent.change(screen.getByRole('textbox', { name: /^Name/ }), { target: { value: 'big' } });
    const go = screen.getByRole('button', { name: /Review/ });
    await waitFor(() => expect(go.hasAttribute('disabled')).toBe(false));
    fireEvent.click(go);
    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain('clusterName: demo');
    expect(dialog.textContent).toContain('namespace: cloister-demo');
  });
});
