vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../../testing/headlamp'));

import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { fixtureData, FORBIDDEN } from '../../api/fixtureData';
import { clearPermissionCache } from '../../api/permissions';
import { hostedCluster, nodePool, PROVIDERS } from '../../model/fixtures';
import { useNav } from '../../shell/nav';
import { answer, forgetAnswers, list } from '../../testing/headlamp';
import { RenderOptions, renderView } from '../../testing/render';
import PoolsView from '.';
import { autoscalePool } from './actions';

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
  const withNetwork = (allowed?: string[]) => {
    const vm = PROVIDERS.find(p => p.metadata.name === 'vm')!;
    const schema = { ...vm.spec.parametersSchema, properties: { ...vm.spec.parametersSchema.properties, network: { type: 'string', title: 'Network', 'x-cloister-widget': 'network' } } };
    return { data: fixtureData({ providers: PROVIDERS.map(p => (p === vm ? { ...vm, spec: { ...vm.spec, parametersSchema: schema } } : p)), clusters: [hostedCluster('demo', { isolation: { allowedNetworks: allowed } })], pools: [] }) };
  };

  it('offers only the networks its cluster allows, and says who can allow more', async () => {
    answer(/network-attachment-definitions/, list('NetworkAttachmentDefinition', [{ metadata: { name: 'lan', namespace: 'net' } }, { metadata: { name: 'other', namespace: 'net' } }]));
    open('/new?cluster=demo&provider=vm', withNetwork());
    expect(await screen.findByText(/This cluster allows no other network\. Who manages the cluster can add one in its isolation settings\./)).toBeTruthy();
  });

  it('lists an allowed network, not the others of this cluster', async () => {
    answer(/network-attachment-definitions/, list('NetworkAttachmentDefinition', [{ metadata: { name: 'lan', namespace: 'net' } }, { metadata: { name: 'other', namespace: 'net' } }]));
    open('/new?cluster=demo&provider=vm', withNetwork(['net/lan']));
    fireEvent.mouseDown(await screen.findByRole('combobox', { name: 'Network' }));
    const options = (await screen.findAllByRole('option')).map(o => o.textContent);
    expect(options).toEqual(['The pod network', 'net/lan']);
    expect(screen.queryByText(/This cluster allows no other network/)).toBeNull();
  });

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

describe('the autoscaling of a pool', () => {
  // A provider of physical machines under a name of its own: its driver says what it is.
  const racks = { ...PROVIDERS.find(p => p.spec.driver === 'metal')!, metadata: { name: 'racks' } };
  const ask = async (provider: string) => {
    const pool = nodePool('demo', 'elastic', { provider, replicas: 1, autoscaling: { min: 1, max: 3 } });
    const data = fixtureData({ providers: [...PROVIDERS, racks], pools: [pool] });
    renderView(null, { data });
    act(() => autoscalePool(data, pool));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: 'One less: Least nodes' }));
    return dialog;
  };

  it('of physical machines keeps at least one node, as the operator asks', async () => {
    const dialog = await ask('racks');
    // Said at the field and beside the button.
    for (const said of within(dialog).getAllByRole('alert')) expect(said.textContent).toMatch(/At least 1: the autoscaler cannot know how big the next physical machine is/);
    expect(within(dialog).getByRole('button', { name: 'Preview the change' }).hasAttribute('disabled')).toBe(true);
    expect(dialog.textContent).toContain('It takes free hosts of the inventory');
  });

  it('of virtual machines may go down to none', async () => {
    const dialog = await ask('vm');
    expect(within(dialog).queryByRole('alert')).toBeNull();
    expect(within(dialog).getByRole('button', { name: 'Preview the change' }).hasAttribute('disabled')).toBe(false);
  });
});
