vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../testing/headlamp'));

import { act, fireEvent, renderHook, screen } from '@testing-library/react';
import React from 'react';
import { InstallGate } from '../shell/Gate';
import { answer, forgetAnswers, refusal, requests } from '../testing/headlamp';
import { renderView } from '../testing/render';
import { CloisterContext } from './context';
import { useApiGroupServed } from './discovery';
import { fixtureData } from './fixtureData';
import { useGateway, useInstall } from './install';

// Discovery keeps a yes for the session: each test looks at a cluster of its own.
let lab = 0;
const cluster = vi.hoisted(() => ({ name: 'lab' }));
vi.mock('./client', async importActual => ({ ...(await importActual<typeof import('./client')>()), currentCluster: () => cluster.name }));

const GROUP = /^\/apis\/cloister\.magesgate\.com$/;
const GATEWAY = /^\/apis\/gateway\.cloister\.magesgate\.com\/v1alpha1$/;
const ENGINE = /^\/apis\/kamaji\.clastix\.io$/;
const CONFIG = /\/clusterconfigs\/k4all-cluster-config$/;
const RELEASE = /\/releasemanifests\/k4all$/;
const refuse = (re: RegExp, status: number) =>
  answer(re, () => {
    throw refusal(status, 'refused');
  });

const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const asked = (re: RegExp) => requests.filter(r => re.test(r.path)).length;

beforeEach(() => {
  vi.useFakeTimers();
  forgetAnswers();
  cluster.name = `lab-${++lab}`;
});
afterEach(() => void vi.useRealTimers());

/** What a person sees: the gate, or the views once Cloister is there. */
function Shell() {
  const [gen, setGen] = React.useState(0);
  const install = useInstall(cluster.name, gen);
  return (
    <CloisterContext.Provider value={fixtureData({ install, refresh: () => setGen(g => g + 1) })}>
      {install.status === 'ready' ? <h1>The views</h1> : <InstallGate install={install} />}
    </CloisterContext.Provider>
  );
}
const title = () => screen.getByRole('heading', { level: 1 }).textContent;
const parts = () => screen.getAllByRole('listitem').map(li => li.textContent);

describe('a page opened before Cloister is there', () => {
  it('opens without a click when it comes', async () => {
    renderView(<Shell />);
    await pass(0);
    expect(title()).toBe("Cloister's engine is not installed here");
    answer(GROUP, {});
    await pass(10_000);
    expect(title()).toBe('The views');
  });

  it('opens on "Check again"', async () => {
    renderView(<Shell />);
    await pass(0);
    answer(GROUP, {});
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }));
    await pass(0);
    expect(title()).toBe('The views');
  });

  it('opens when the API server answers again', async () => {
    refuse(GROUP, 503);
    renderView(<Shell />);
    await pass(0);
    expect(title()).toBe('Cloister cannot tell whether its engine is here');
    answer(GROUP, {});
    await pass(5_000);
    expect(title()).toBe('The views');
  });
});

describe('looking for it', () => {
  const look = () => renderHook(() => useInstall(cluster.name, 0));

  it('ends when it is there', async () => {
    answer(GROUP, {});
    answer(GATEWAY, {});
    const { result } = look();
    await pass(0);
    expect(result.current).toEqual({ status: 'ready' });
    const before = requests.length;
    await pass(60_000);
    expect(requests.length).toBe(before);
  });

  it('ends when the page is closed', async () => {
    const { unmount } = look();
    await pass(0);
    unmount();
    const before = requests.length;
    await pass(60_000);
    expect(requests.length).toBe(before);
  });

  it('does not stop at a gateway that is down: the views say so', async () => {
    answer(GROUP, {});
    refuse(GATEWAY, 503);
    const { result } = look();
    await pass(0);
    expect(result.current).toEqual({ status: 'ready' });
  });

  it('brings the app-bar badge along, which asked when nothing was there', async () => {
    const badge = renderHook(() => useApiGroupServed('cloister.magesgate.com'));
    await pass(0);
    expect(badge.result.current).toBe(false);
    answer(GROUP, {});
    look();
    await pass(0);
    expect(badge.result.current).toBe(true);
  });
});

describe('the gateway', () => {
  it('that starts late is found within seconds, then asked about once a minute', async () => {
    const { result } = renderHook(() => useGateway(cluster.name, 0));
    await pass(0);
    expect(result.current).toBe('missing');
    refuse(GATEWAY, 503);
    await pass(5_000);
    expect(result.current).toBe('unavailable');
    answer(GATEWAY, {});
    await pass(5_000);
    expect(result.current).toBe('ready');
    const before = asked(GATEWAY);
    await pass(59_000);
    expect(asked(GATEWAY)).toBe(before);
    await pass(1_000);
    expect(asked(GATEWAY)).toBe(before + 1);
  });
});

describe('while k4all installs it', () => {
  const off = { state: 'Skipped', message: 'feature gate "cloister" is off' };
  const release = (engine: object, cloister: object) => ({
    spec: { components: { cloister: { featureGate: 'cloister', dependsOn: ['cloister-engine'] }, 'cloister-engine': { featureGate: 'cloister', dependsOn: ['cert-manager'] }, 'cert-manager': {} } },
    status: { components: { cloister, 'cloister-engine': engine } },
  });
  beforeEach(() => answer(CONFIG, { spec: { features: { cloister: { enabled: true } } } }));

  // As seen on a cluster: the operator writes the states at the end, the gateway answers some seconds after the CRDs.
  it('says how far it is, and opens when the gateway answers', async () => {
    answer(RELEASE, release(off, off));
    renderView(<Shell />);
    await pass(0);
    expect(title()).toBe('k4all is installing Cloister');
    expect(parts()).toEqual(['cloister-engineNot installed yet', 'cloisterNot installed yet']);
    answer(ENGINE, {});
    await pass(5_000);
    expect(parts()).toEqual(['cloister-engineBeing installed', 'cloisterNot installed yet']);
    answer(GROUP, {});
    refuse(GATEWAY, 503);
    await pass(5_000);
    expect(title()).toBe('k4all is installing Cloister');
    answer(GATEWAY, {});
    await pass(10_000);
    expect(title()).toBe('The views');
  });

  it('opens when k4all is done, also if the gateway does not answer', async () => {
    answer(RELEASE, release(off, off));
    renderView(<Shell />);
    await pass(0);
    answer(GROUP, {});
    refuse(GATEWAY, 503);
    answer(RELEASE, release({ state: 'Installed' }, { state: 'Installed' }));
    await pass(10_000);
    expect(title()).toBe('The views');
  });

  it('says why it stopped after the CRDs, also on a page opened later', async () => {
    answer(GROUP, {});
    answer(RELEASE, release({ state: 'Installed' }, { state: 'Failed', message: 'dial tcp: no such host' }));
    renderView(<Shell />);
    await pass(0);
    expect(title()).toBe('k4all could not install Cloister yet');
    expect(parts()).toEqual(['cloister-engineInstalled', 'cloisterFaileddial tcp: no such host']);
  });

  it('a role that may not read k4all gets the general page', async () => {
    refuse(CONFIG, 403);
    renderView(<Shell />);
    await pass(0);
    expect(title()).toBe("Cloister's engine is not installed here");
  });

  it('an answer that did not come is not "not installed"', async () => {
    refuse(RELEASE, 503);
    renderView(<Shell />);
    await pass(0);
    expect(title()).toBe('Cloister cannot tell whether its engine is here');
    expect(screen.getByText(/did not say whether k4all is installing it/)).toBeTruthy();
  });
});
