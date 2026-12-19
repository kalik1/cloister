vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../testing/headlamp'));

import { fireEvent, screen } from '@testing-library/react';
import { InstallState } from '../api/context';
import { fixtureData, FORBIDDEN } from '../api/fixtureData';
import { renderView } from '../testing/render';
import { GatewayNotice, InstallGate, ListProblem } from './Gate';
import { clusterHref, hrefFor, k4allAddonUrl, useNav, workloadLink } from './nav';
import { GlobalSearch } from './Search';

describe('addresses', () => {
  it('of pages of Cloister, with what they were asked', () => {
    expect(hrefFor('overview')).toBe('/cloister');
    expect(clusterHref('demo', 'nodes', 'm1')).toBe('/cloister/clusters/demo/nodes/m1');
    expect(clusterHref('demo', 'events', undefined, { q: 'a b', kind: '' })).toBe('/cloister/clusters/demo/events?q=a+b');
  });

  it("of k4all's settings: tabs of one page, or a page", () => {
    expect([k4allAddonUrl('features'), k4allAddonUrl('virtualization')]).toEqual(['/k4all/settings?tab=features', '/k4all/settings/virtualization']);
  });

  it.each([
    ['VirtualMachine/ns/m', '/hangar/vm/ns/m', 'Open in Hangar'],
    ['Pod/ns/m', '/pods/ns/m', 'Open the pod'],
    ['Host//dell', '/cloister/hosts/host/dell', 'Open the host'],
    ['AWSMachine/ns/m', null, 'm'],
  ])("of a machine's workload: %s", (w, href, label) => expect(workloadLink(w)).toMatchObject({ href, label }));

  it('nothing without a workload', () => expect(workloadLink(undefined)).toBeNull());
});

const gate = (install: InstallState, k4all = false) => {
  const data = fixtureData();
  renderView(<InstallGate install={install} />, { data: { ...data, capabilities: { ...data.capabilities, k4all } } });
};

describe('without the engine', () => {
  it('says it is looking', () => {
    gate({ status: 'checking' } as InstallState);
    expect(screen.getByRole('status').textContent).toContain('Looking for Cloister');
  });

  it('says what to install, and what k4all brings', () => {
    gate({ status: 'notInstalled' } as InstallState, true);
    expect(screen.getByRole('heading', { name: "Cloister's engine is not installed here" })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'its settings' }).getAttribute('href')).toBe('/k4all/settings?tab=features');
  });

  it('says how far k4all is with installing it, not what to install', () => {
    gate({ status: 'notInstalled', k4all: [{ name: 'cloister-engine', state: 'done' }, { name: 'cloister', state: 'running' }] }, true);
    expect(screen.getByRole('heading', { name: 'k4all is installing Cloister' })).toBeTruthy();
    expect(screen.getAllByRole('listitem').map(li => li.textContent)).toEqual(['cloister-engineInstalled', 'cloisterBeing installed']);
    expect(screen.getByRole('link', { name: "k4all's settings" }).getAttribute('href')).toBe('/k4all/settings?tab=features');
    expect(screen.queryByText(/a cluster administrator installs/)).toBeNull();
  });

  it('says why k4all could not', () => {
    gate({ status: 'notInstalled', k4all: [{ name: 'cloister-engine', state: 'failed', message: 'dial tcp: no such host' }] }, true);
    expect(screen.getByRole('heading', { name: 'k4all could not install Cloister yet' })).toBeTruthy();
    expect(screen.getByText('dial tcp: no such host')).toBeTruthy();
    expect(screen.getByText(/tries again on its own/)).toBeTruthy();
  });

  it('says when it cannot tell, and tries again', () => {
    gate({ status: 'unknown', reason: 'The API server answers 503.' } as InstallState);
    expect(screen.getByText('The API server answers 503.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});

describe('notices', () => {
  it('a list the role cannot read', () => {
    renderView(<ListProblem list={FORBIDDEN} what="the hosts" />);
    expect(screen.getByText('Your role cannot list the hosts')).toBeTruthy();
  });

  it('a gateway that is down, with where to look', () => {
    const data = fixtureData();
    renderView(<GatewayNotice what="its nodes" />, { data: { ...data, capabilities: { ...data.capabilities, gateway: 'unavailable' } } });
    expect(screen.getByText("Cloister's gateway does not answer")).toBeTruthy();
    expect(screen.getByText('cloister-gateway')).toBeTruthy();
  });
});

describe('the search', () => {
  const Where = () => <output>{useNav().a}</output>;

  it('"/" goes to it, Enter opens the first result', async () => {
    renderView(
      <>
        <GlobalSearch />
        <Where />
      </>
    );
    fireEvent.keyDown(window, { key: '/' });
    const box = screen.getByRole('combobox');
    expect(document.activeElement).toBe(box);
    fireEvent.change(box, { target: { value: 'sandbox' } });
    await screen.findAllByRole('option');
    fireEvent.keyDown(box, { key: 'Enter' });
    expect(screen.getByRole('status').textContent).toBe('sandbox');
  });
});
