vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../../testing/headlamp'));

import { act, fireEvent, screen } from '@testing-library/react';
import { cpNamespace } from '../../model/names';
import { tasks } from '../../model/tasks';
import { useNav } from '../../shell/nav';
import { renderView } from '../../testing/render';
import ActivityView, { targetHref } from '.';

const View = () => <ActivityView {...useNav()} />;

describe('where an operation leads', () => {
  it.each([
    ['HostedCluster', undefined, 'demo', '/cloister/clusters/demo'],
    ['NodePool', cpNamespace('demo'), 'workers', '/cloister/pools/demo/workers'],
    ['NodePool', 'default', 'workers', null],
    ['Job', cpNamespace('demo'), 'x', null],
  ])('%s in %s', (kind, namespace, name, want) => expect(targetHref({ target: { kind, namespace, name } })).toBe(want));
});

describe('the activity list', () => {
  afterEach(() => act(() => tasks.clearFinished()));

  it('is empty with what will show in it', () => {
    renderView(<View />, { at: '/cloister/activity' });
    expect(screen.getByText('Nothing yet')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Clear finished' }).hasAttribute('disabled')).toBe(true);
  });

  it('shows outcomes, filters from the URL, and searches the answers', () => {
    tasks.add({ title: 'Pause demo', status: 'done', target: { kind: 'HostedCluster', name: 'demo' }, message: 'Paused.' });
    tasks.add({ title: 'Upgrade demo', status: 'failed', target: { kind: 'HostedCluster', name: 'demo' }, message: 'The version is not offered.' });
    renderView(<View />, { at: '/cloister/activity?status=failed' });
    expect(screen.getByText('Upgrade demo')).toBeTruthy();
    expect(screen.queryByText('Pause demo')).toBeNull();
    fireEvent.change(screen.getByRole('textbox', { name: 'Search' }), { target: { value: 'something else' } });
    expect(screen.getByText('Nothing matches')).toBeTruthy();
  });
});
