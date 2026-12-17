vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../testing/headlamp'));

import { render, screen } from '@testing-library/react';
import React from 'react';
import { MemoryRouter } from 'react-router-dom';
import { hostedCluster } from '../model/fixtures';
import { LABELS } from '../model/types';
import { answer, detailsSections, forgetAnswers } from '../testing/headlamp';
import { registerDetailsSections } from '.';

registerDetailsSections();
const show = (resource: unknown) => render(<MemoryRouter>{detailsSections[0]({ resource }) as React.ReactNode}</MemoryRouter>);
const pod = (labels: Record<string, string>) => ({ kind: 'Pod', jsonData: { metadata: { name: 'p', labels } } });

describe("the section on Headlamp's own pages", () => {
  afterEach(forgetAnswers);

  it('says which cluster a node belongs to, with its state and the way to it', async () => {
    answer(/hostedclusters\/demo/, hostedCluster('demo'));
    show(pod({ [LABELS.cluster]: 'demo', [LABELS.pool]: 'workers', [LABELS.machine]: 'm1', [LABELS.role]: 'node' }));
    expect(await screen.findByText('Ready')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open in Cloister' }).getAttribute('href')).toBe('/cloister/clusters/demo/nodes/m1');
    expect(screen.getByRole('link', { name: 'Its node pool' }).getAttribute('href')).toBe('/cloister/pools/demo/workers');
  });

  it('still says the cluster when the role cannot read it', () => {
    show(pod({ [LABELS.cluster]: 'demo', [LABELS.role]: 'etcd' }));
    expect(screen.getByText('demo')).toBeTruthy();
  });

  it('shows nothing on other objects', () => {
    expect(show(pod({})).container.textContent).toBe('');
    expect(show({ kind: 'Service', metadata: { name: 's' } }).container.textContent).toBe('');
  });
});
