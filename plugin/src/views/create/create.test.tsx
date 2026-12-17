vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../../testing/headlamp'));

import { fireEvent, screen, within } from '@testing-library/react';
import { fixtureData, LOADING } from '../../api/fixtureData';
import { clearPermissionCache } from '../../api/permissions';
import { CONFIG, PROVIDERS } from '../../model/fixtures';
import { useNav } from '../../shell/nav';
import { answer, forgetAnswers } from '../../testing/headlamp';
import { RenderOptions, renderView } from '../../testing/render';
import CreateView from '.';

// A whole page is drawn each time: seconds on a busy machine.
vi.setConfig({ testTimeout: 30_000 });

function At() {
  const nav = useNav();
  return <CreateView a={nav.a} b={nav.b} c={nav.c} query={nav.query} />;
}
const open = (path = '', o: RenderOptions = {}) => renderView(<At />, { at: `/cloister/create${path}`, ...o });
const name = (x: string) => fireEvent.change(screen.getByRole('textbox', { name: /^Name/ }), { target: { value: x } });
const review = () => fireEvent.click(screen.getByRole('button', { name: 'Review and create' }));

beforeEach(() => {
  forgetAnswers();
  clearPermissionCache();
  window.localStorage.clear();
  answer(/selfsubjectaccessreviews/, { status: { allowed: true } });
});

describe('the new-cluster wizard', () => {
  it('needs a name only, and says so when asked to create without one', () => {
    open();
    review();
    expect(screen.getByRole('status').textContent).toMatch(/To fix first/);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('previews the cluster with its first pool, and a dry run stores nothing', async () => {
    open();
    name('team-blue');
    review();
    const dialog = await screen.findByRole('dialog');
    const text = dialog.textContent ?? '';
    expect(text).toContain('kind: HostedCluster');
    expect(text).toContain('kind: NodePool');
    expect(text).toContain('cloister-team-blue');
    const dry: unknown[] = [];
    answer(/hostedclusters|nodepools/, (_p: string, init: { body?: string }, query?: Record<string, string>) => {
      dry.push(query?.dryRun);
      return JSON.parse(init.body ?? '{}');
    });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Validate' }));
    expect(await within(dialog).findByText('Valid')).toBeTruthy();
    expect(dry.length).toBeGreaterThan(0);
    expect(dry.every(x => x === 'All')).toBe(true);
  });

  it('refuses nodes that share the kernel until somebody accepts it', async () => {
    open('?provider=pod');
    name('lab');
    expect(screen.getByText("These nodes share this cluster's kernel")).toBeTruthy();
    review();
    expect(screen.queryByRole('dialog')).toBeNull();
    fireEvent.click(screen.getByRole('checkbox', { name: /I understand/ }));
    review();
    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain('allowSharedKernel: true');
  });

  it('says that the nodes reach the local network, and closes it in one click', async () => {
    open();
    name('team-blue');
    expect(screen.getByText(/reach the internet and also the other machines of your network/)).toBeTruthy();
    fireEvent.click(screen.getByRole('checkbox', { name: /Close your local network/ }));
    expect(screen.getByText(/a NAS for volumes, a private registry/)).toBeTruthy();
    expect(screen.getByLabelText(/^Exceptions/)).toBeTruthy();
    review();
    const text = (await screen.findByRole('dialog')).textContent;
    for (const r of ['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16']) expect(text).toContain(r);
  });

  it('offers no switch for physical nodes, and says who limits them', () => {
    open('?provider=metal');
    expect(screen.getAllByText(/only its firewalls limit them/).length).toBeGreaterThan(0);
    expect(screen.queryByRole('checkbox', { name: /Close your local network/ })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'All settings' }));
    expect(screen.getByText(/This cluster does not limit the network of its nodes/)).toBeTruthy();
    expect(screen.queryByText(/Nodes cannot reach this cluster/)).toBeNull();
  });

  it('says when nothing enforces the network rules', () => {
    const platform = { ...CONFIG.status!.platform, networkPolicyEngine: '' };
    open('', { data: fixtureData({ configs: [{ ...CONFIG, status: { ...CONFIG.status, platform } }] }) });
    expect(screen.getByText('Nothing here enforces it')).toBeTruthy();
  });

  it('says why a provider cannot be used', () => {
    open();
    expect(screen.getByRole('radio', { name: /Physical machines/ }).hasAttribute('disabled')).toBe(true);
    expect(screen.getAllByText(/boot server/).length).toBeGreaterThan(0);
  });

  it('opens every setting on the same draft, and shows the YAML', () => {
    open();
    name('team-blue');
    fireEvent.click(screen.getByRole('button', { name: 'All settings' }));
    expect((screen.getByRole('textbox', { name: /^Name/ }) as HTMLInputElement).value).toBe('team-blue');
    fireEvent.click(screen.getByRole('button', { name: 'YAML' }));
    expect(document.body.textContent).toContain('name: team-blue');
  });

  it('tells who cannot create before they fill anything in', () => {
    const data = fixtureData();
    open('', { data: { ...data, permissions: { ...data.permissions, manageClusters: false } } });
    expect(screen.getByRole('status').textContent).toContain('cannot create clusters');
  });

  it('waits for the lists, and stands a cluster without providers', () => {
    const { unmount } = open('', { data: fixtureData({ providers: LOADING }) });
    expect(screen.getByText(/Looking at what this cluster offers/)).toBeTruthy();
    unmount();
    open('', { data: fixtureData({ providers: [] }) });
    expect(screen.getByRole('heading', { level: 1, name: 'New cluster' })).toBeTruthy();
  });

  it('works with external providers it knows nothing about', () => {
    const aws = { ...PROVIDERS[0], metadata: { name: 'aws' }, spec: { ...PROVIDERS[0].spec, displayName: 'AWS', type: 'ClusterAPI' as const, driver: undefined, isolation: { level: 'External' as const }, parametersSchema: { type: 'object', required: ['region'], properties: { region: { type: 'string', title: 'Region', enum: ['eu-south-1', 'eu-west-1'] } } } } };
    open('?provider=aws', { data: fixtureData({ providers: [...PROVIDERS, aws] }) });
    expect((screen.getByRole('radio', { name: /AWS/ }) as HTMLInputElement).checked).toBe(true);
  });
});

describe('the progress of a new cluster', () => {
  it('shows the steps of one that is being made', () => {
    open('/next');
    expect(screen.getByRole('heading', { level: 1 }).textContent).toMatch(/next/i);
    expect(document.body.textContent).toMatch(/etcd/);
  });

  it('ends with the kubeconfig', () => {
    open('/demo');
    expect(screen.getByRole('button', { name: /kubeconfig/i })).toBeTruthy();
  });
});
