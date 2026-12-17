vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../../testing/headlamp'));

import { screen, within } from '@testing-library/react';
import { fixtureData, FORBIDDEN, LOADING } from '../../api/fixtureData';
import { renderView } from '../../testing/render';
import OverviewView from '.';

describe('the overview', () => {
  it('says how every cluster is, draws its plan and links to it', () => {
    renderView(<OverviewView />);
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('1 of 3 clusters are ready. sandbox is degraded: One node of pool pods is not ready. next is being built.');
    const plans = within(screen.getByRole('list', { name: 'Plans of the clusters' }));
    expect(plans.getAllByRole('link').map(a => a.getAttribute('href'))).toEqual(['/cloister/clusters/demo', '/cloister/clusters/next', '/cloister/clusters/sandbox']);
    expect(plans.getByRole('img', { name: /^Plan of Demo: the wall is virtual machines/ })).toBeTruthy();
  });

  it('lists what needs attention with the page that fixes it, and hosts that wait', () => {
    renderView(<OverviewView />);
    const row = screen.getByText('sandbox is degraded').closest('li')!;
    expect(within(row).getByRole('link', { name: 'Open its nodes' }).getAttribute('href')).toBe('/cloister/clusters/sandbox/nodes');
    expect(screen.getByRole('heading', { name: '1 machine waits for your approval' })).toBeTruthy();
    expect(screen.getAllByRole('link', { name: 'Review it' }).map(a => a.getAttribute('href'))).toContain('/cloister/hosts/host/dell-7xk2p13');
  });

  it('adds up what the clusters reserve here', () => {
    renderView(<OverviewView />);
    expect(screen.getByRole('img', { name: 'CPUs: hosted clusters reserve 2.75 of 16' })).toBeTruthy();
  });

  it('is a first-run guide without clusters, with what each kind of node needs', () => {
    renderView(<OverviewView />, { data: fixtureData({ clusters: [], pools: [] }) });
    expect(screen.getByRole('link', { name: 'Create the first cluster' }).getAttribute('href')).toBe('/cloister/create');
    expect(screen.getByText(/Missing: the boot server/)).toBeTruthy();
    expect(screen.queryByText('Taken here')).toBeNull();
  });

  it('turns the create button off with the reason for a role that cannot', () => {
    const data = fixtureData({ clusters: [], pools: [] });
    renderView(<OverviewView />, { data: { ...data, permissions: { ...data.permissions, manageClusters: false } } });
    expect(screen.getByRole('button', { name: 'Create the first cluster' }).hasAttribute('disabled')).toBe(true);
    expect(screen.getAllByLabelText('Your role cannot create hosted clusters (cloister-admin)').length).toBeGreaterThan(0);
  });

  it('lets a role that cannot list open a cluster by its name', () => {
    renderView(<OverviewView />, { data: fixtureData({ clusters: FORBIDDEN }) });
    expect(screen.getByText('Your role cannot list every hosted cluster')).toBeTruthy();
    expect(screen.getByRole('textbox', { name: 'Name of the cluster' })).toBeTruthy();
  });

  it('waits for the list before saying anything', () => {
    renderView(<OverviewView />, { data: fixtureData({ clusters: LOADING }) });
    expect(screen.getByText('Reading the hosted clusters…')).toBeTruthy();
  });
});
