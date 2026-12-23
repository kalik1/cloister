vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../../testing/headlamp'));

import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { fixtureData, FORBIDDEN } from '../../api/fixtureData';
import { clearPermissionCache } from '../../api/permissions';
import { clusterPod, CONFIG, fixtureLists, hostedCluster, nodePool } from '../../model/fixtures';
import { useNav } from '../../shell/nav';
import { answer, forgetAnswers, list, refusal, requests, setHeadlampClusters } from '../../testing/headlamp';
import { RenderOptions,renderView } from '../../testing/render';
import ClustersView from '../clusters';
import { editEffects } from './EditPage';

// A whole page is drawn each time: seconds on a busy machine.
vi.setConfig({ testTimeout: 30_000 });

function At() {
  const nav = useNav();
  return <ClustersView a={nav.a} b={nav.b} c={nav.c} query={nav.query} />;
}
const open = (path: string, o: RenderOptions = {}) => renderView(<At />, { at: `/cloister/clusters/${path}`, ...o });
const GW = '/apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/demo';

/** What the user may do: everything, except what `no` matches ("<verb> <resource>/<subresource>"). */
function allow(no: RegExp = /^$/) {
  answer(/selfsubjectaccessreviews/, (_p: string, init: { body?: string }) => {
    const a = JSON.parse(init.body ?? '{}').spec.resourceAttributes;
    return { status: { allowed: !no.test(`${a.verb} ${a.resource}/${a.subresource ?? ''}`) } };
  });
}

beforeEach(() => {
  forgetAnswers();
  setHeadlampClusters([{ name: 'lab', server: 'https://10.96.0.1:443' }]);
  clearPermissionCache();
  window.localStorage.clear();
  allow();
});

const node = (name: string) => ({
  kind: 'Node',
  metadata: { name, creationTimestamp: '2026-12-10T00:00:00Z' },
  status: { conditions: [{ type: 'Ready', status: 'True' }, { type: 'MemoryPressure', status: 'True' }], nodeInfo: { kubeletVersion: 'v1.34.2', osImage: 'Ubuntu 24.04' }, allocatable: { cpu: '2', memory: '4Gi', pods: '110' } },
});

describe('the list of clusters', () => {
  it('filters plans by words and state, and says how many match', () => {
    renderView(<At />, { at: '/cloister/clusters' });
    fireEvent.change(screen.getByRole('textbox', { name: 'Filter' }), { target: { value: 'visit' } });
    expect(within(screen.getByRole('list', { name: 'Clusters' })).queryAllByRole('link')).toHaveLength(1);
    expect(screen.getByText('1 of 3')).toBeTruthy();
    fireEvent.change(screen.getByRole('textbox', { name: 'Filter' }), { target: { value: 'nothing like this' } });
    expect(screen.getByText('No cluster matches')).toBeTruthy();
  });

  it('is a table when asked, and remembers it', () => {
    renderView(<At />, { at: '/cloister/clusters' });
    fireEvent.click(screen.getByRole('button', { name: 'Table' }));
    expect(screen.getByRole('table', { name: 'Hosted clusters' })).toBeTruthy();
    expect(JSON.parse(window.localStorage.getItem('cloister.settings')!).clusterLayout).toBe('table');
  });
});

describe("a cluster's page", () => {
  it('opens on the summary: state, address, conditions and what separates it', async () => {
    open('demo');
    expect(screen.getByRole('heading', { level: 1, name: 'Demo' })).toBeTruthy();
    expect(screen.getAllByText('https://192.0.2.10:31443').length).toBeGreaterThan(0);
    expect(screen.getByText('Every node has its own kernel')).toBeTruthy();
    expect(screen.getByText('Calico keeps the nodes inside their wall')).toBeTruthy();
    expect(screen.getAllByRole('tab').map(x => x.textContent)).toEqual(['Summary', 'Nodes', 'Workloads', 'Control plane', 'Backups', 'Networking', 'Access', 'Events', 'YAML']);
    expect(screen.getByRole('link', { name: 'v1.34.3 is out' }).getAttribute('href')).toBe('/cloister/clusters/demo/upgrade');
  });

  it('says that a cluster is not there', () => {
    open('gone');
    expect(screen.getByText('There is no cluster gone')).toBeTruthy();
  });

  it('remembers a cluster opened by a link when the role cannot list', async () => {
    const add = vi.fn();
    open('mine', { data: fixtureData({ clusters: FORBIDDEN, known: { names: [], add, remove: () => undefined } }) });
    await waitFor(() => expect(add).toHaveBeenCalledWith('mine'));
  });

  it('says what is missing when nothing enforces the network policies', () => {
    const config = { ...CONFIG, status: { ...CONFIG.status, platform: { ...CONFIG.status!.platform, networkPolicyEngine: '' } } };
    open('demo', { data: fixtureData({ configs: [config] }) });
    expect(screen.getByText('Network policies are written, but nothing enforces them')).toBeTruthy();
  });

  it('turns changes off with the reason', async () => {
    allow(/^(patch|delete) hostedclusters/);
    open('demo');
    await waitFor(() => expect(screen.getAllByLabelText(/Your role cannot change this cluster/).length).toBeGreaterThan(0));
    fireEvent.click(screen.getByRole('button', { name: 'More' }));
    const del = screen.getByRole('menuitem', { name: /Delete the cluster/ });
    expect(del.getAttribute('aria-disabled')).toBe('true');
    expect(del.textContent).toContain('Your role cannot delete this cluster');
  });

  it('a protected cluster cannot be deleted before the protection is off', () => {
    open('demo', { data: fixtureData({ clusters: [hostedCluster('demo', { deletionProtection: true })] }) });
    fireEvent.click(screen.getByRole('button', { name: 'More' }));
    expect(screen.getByRole('menuitem', { name: /Delete the cluster/ }).textContent).toContain('stop protecting it first');
  });

  it('deleting says what is lost and asks for the name', async () => {
    answer(/hostedclusters\/demo$/, { status: 'Success' });
    open('demo');
    await waitFor(() => expect(requests.some(r => r.path.includes('selfsubject'))).toBe(true));
    fireEvent.click(screen.getByRole('button', { name: 'More' }));
    fireEvent.click(screen.getByRole('menuitem', { name: /Delete the cluster/ }));
    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain('3 virtual machines are deleted with their disks.');
    expect(dialog.textContent).toContain('This cannot be undone.');
    expect((within(dialog).getByRole('button', { name: 'Delete cluster' }) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe('nodes', () => {
  it('shows a machine from birth to death with the live node, and links to its VM in Hangar', async () => {
    const m = fixtureLists().pools[0].status!.machines![0];
    answer(/proxy\/api\/v1\/nodes$/, list('Node', [node(m.name), node('old-server')]));
    answer(/proxy\/api\/v1\/pods$/, list('Pod', []));
    open(`demo/nodes/${m.name}`);
    await waitFor(() => expect(screen.getAllByText('It runs out of memory').length).toBeGreaterThan(0));
    const life = within(screen.getByRole('list', { name: 'Life of the node' })).getAllByRole('listitem');
    expect(life.map(x => x.textContent)).toHaveLength(4);
    expect(screen.getAllByRole('link', { name: 'Open in Hangar' })[0].getAttribute('href')).toBe(`/hangar/vm/cloister-demo-nodes/${m.name}`);
    expect(screen.getByRole('heading', { name: 'Joined by hand (1)' })).toBeTruthy();
  });

  it('a cluster without pools offers one', () => {
    open('demo/nodes', { data: fixtureData({ pools: [] }) });
    expect(screen.getByText('No node pool yet')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Add a node pool' }).getAttribute('href')).toBe('/cloister/pools/new?cluster=demo');
  });
});

describe('workloads', () => {
  it('reads them through the gateway and hides the parts of Kubernetes until asked', async () => {
    const dep = (name: string, namespace: string, ready: number) => ({ metadata: { name, namespace, creationTimestamp: '2026-12-10T00:00:00Z' }, spec: { replicas: 2, template: { spec: { containers: [{ image: `example/${name}:1` }] } } }, status: { readyReplicas: ready } });
    for (const k of ['statefulsets', 'daemonsets', 'jobs', 'cronjobs']) answer(new RegExp(`${k}$`), list('X', []));
    answer(/namespaces$/, list('Namespace', [{ metadata: { name: 'shop' } }, { metadata: { name: 'kube-system' } }]));
    answer(/deployments$/, list('Deployment', [dep('web', 'shop', 1), dep('coredns', 'kube-system', 2)]));
    answer(/pods$/, list('Pod', []));
    open('demo/workloads');
    expect(await screen.findByText('web')).toBeTruthy();
    expect(screen.getByText('1 of 2 ready')).toBeTruthy();
    expect(screen.queryByText('coredns')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Show the parts of Kubernetes' }));
    expect(screen.getByText('coredns')).toBeTruthy();
    expect(requests.some(r => r.path === `${GW}/proxy/apis/apps/v1/deployments`)).toBe(true);
    expect(requests.every(r => r.method === 'GET' || r.path.includes('selfsubject'))).toBe(true);
  });

  it('opens the log of a pod', async () => {
    const pod = clusterPod('x', 'web-1', 'web', { namespace: 'shop' });
    answer(/namespaces$/, list('Namespace', []));
    answer(/proxy\/api\/v1\/pods$/, list('Pod', [pod]));
    answer(/pods\/web-1\/log$/, 'hello from the pod');
    open('demo/workloads/pods');
    fireEvent.click(await screen.findByRole('button', { name: 'Log of web-1' }));
    expect(await screen.findByText('hello from the pod')).toBeTruthy();
  });

  it('says what is missing without the gateway', () => {
    const data = fixtureData();
    open('demo/workloads', { data: { ...data, capabilities: { ...data.capabilities, gateway: 'missing' } } });
    expect(screen.getByText("Cloister's gateway is not installed")).toBeTruthy();
  });

  it('a hosted API server that does not answer is told apart from a missing right', async () => {
    answer(/proxy\//, () => {
      throw refusal(503, 'no endpoints');
    });
    open('demo/workloads/pods');
    expect(await screen.findByText(/The gateway does not reach the hosted API server/)).toBeTruthy();
  });
});

describe('control plane and backups', () => {
  it('shows the pods by part, what etcd can lose, and certificates by date', async () => {
    const c = hostedCluster('demo', { etcd: { replicas: 3, size: '4Gi' } }, { etcd: { desired: 3, ready: 3 }, certificates: [{ name: 'apiserver', notAfter: '2026-12-20T00:00:00Z' }] });
    answer(/cloister-demo\/pods$/, list('Pod', [clusterPod('demo', 'demo-cp-1', 'control-plane', { restarts: 2 }), clusterPod('demo', 'demo-etcd-0', 'etcd')]));
    open('demo/control-plane', { data: fixtureData({ clusters: [c] }) });
    expect(within(await screen.findByRole('table', { name: 'Control plane pods' })).getByText('demo-cp-1')).toBeTruthy();
    expect(screen.getByText('1 more member before it stops accepting changes')).toBeTruthy();
    expect(screen.getByText('Ends soon')).toBeTruthy();
  });

  it('says why the pods cannot be read', async () => {
    answer(/cloister-demo\/pods$/, () => {
      throw refusal(403, 'forbidden');
    });
    open('demo/control-plane');
    expect(await screen.findByText('The pods of its control plane cannot be read')).toBeTruthy();
  });

  it('shows the plan of the snapshots and the runs', async () => {
    const job = { metadata: { name: 'demo-etcd-snapshots-1', labels: { 'cloister.magesgate.com/role': 'etcd-snapshot' }, ownerReferences: [{ kind: 'CronJob', name: 'x' }] }, status: { startTime: '2026-12-17T06:00:00Z', completionTime: '2026-12-17T06:00:20Z', conditions: [{ type: 'Complete', status: 'True' }] } };
    answer(/jobs$/, list('Job', [job]));
    answer(/cloister-demo\/pods$/, list('Pod', []));
    open('demo/backups');
    expect(screen.getByText('Every 6 hours at 00 past (UTC)')).toBeTruthy();
    expect(within(await screen.findByRole('table', { name: 'Snapshot runs' })).getByText('The plan')).toBeTruthy();
  });

  const FILE = { name: 'etcd-20261217T100000Z.db', time: '2026-12-17T10:00:00Z', sizeBytes: 12_000_000 };
  const withFile = (etcd: object = {}) => ({ data: fixtureData({ clusters: [hostedCluster('demo', {}, { etcd: { desired: 1, ready: 1, snapshots: [FILE], ...etcd } })] }) });

  it('restores a snapshot after the name is typed, and says first what is lost', async () => {
    open('demo/backups', withFile());
    fireEvent.click(within(await screen.findByRole('table', { name: 'Snapshots' })).getByRole('button', { name: /^Restore the snapshot of / }));
    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain('in the last 2 hours is lost');
    expect(dialog.textContent).toContain('restore-snapshot: etcd-20261217T100000Z.db');
    const go = within(dialog).getByRole('button', { name: 'Restore' }) as HTMLButtonElement;
    expect(go.disabled).toBe(true);
    fireEvent.change(within(dialog).getByRole('textbox', { name: 'Type demo to confirm' }), { target: { value: 'demo' } });
    await waitFor(() => expect(go.disabled).toBe(false));
  });

  it('shows the step of the restore that runs, and takes no other meanwhile', async () => {
    open('demo/backups', withFile({ restore: { snapshot: FILE.name, startedAt: '2026-12-17T11:59:00Z', result: 'Running', step: 'Writing', message: 'Writing the snapshot' } }));
    expect(within(screen.getByRole('list', { name: 'Steps of the restore' })).getByText('Write it to every etcd member').closest('li')!.getAttribute('aria-current')).toBe('step');
    expect((within(await screen.findByRole('table', { name: 'Snapshots' })).getByRole('button', { name: /Restore/ }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('shows why a restore was refused: it leaves no other trace', async () => {
    const refused = { metadata: { name: 'r', namespace: 'default' }, type: 'Warning', reason: 'RestoreRefused', message: 'The cluster has 3 etcd members: a restore works with one for now', lastTimestamp: '2026-12-17T11:58:00Z', involvedObject: { kind: 'HostedCluster', name: 'demo' } };
    answer(/events$/, (path: string) => list('Event', path.includes('/default/') ? [refused] : []));
    open('demo/backups', withFile());
    expect(await screen.findByText('The last restore was refused')).toBeTruthy();
    expect(screen.getByText('The cluster has 3 etcd members: a restore works with one for now')).toBeTruthy();
  });

  it('an older Cloister saves snapshots without listing them: the tab says so', async () => {
    open('demo/backups', { data: fixtureData({ clusters: [hostedCluster('demo', {}, { etcd: { desired: 1, ready: 1, lastSnapshot: { time: '2026-12-17T11:00:00Z', result: 'Succeeded' } } })] }) });
    expect(await screen.findByText('The files are not listed')).toBeTruthy();
    expect(screen.queryByText('No snapshot yet')).toBeNull();
  });

  it('an operator may take snapshots, not restore them', async () => {
    allow(/adminkubeconfig/);
    open('demo/backups', withFile());
    await waitFor(() => expect((screen.getByRole('button', { name: /^Restore/ }) as HTMLButtonElement).disabled).toBe(true));
    expect((screen.getByRole('button', { name: 'Take one now' }) as HTMLButtonElement).disabled).toBe(false);
  });
});

describe('networking', () => {
  it('draws who can reach whom, with the same facts in words', () => {
    open('demo/networking');
    expect(screen.getByRole('img', { name: /^Who can reach whom around Demo\. Open: .*Closed: .*its nodes to this cluster/ })).toBeTruthy();
    expect(screen.getByText('Closed for 192.168.0.0/16.')).toBeTruthy();
  });

  it('shows the open ways when policies are off', () => {
    open('demo/networking', { data: fixtureData({ clusters: [hostedCluster('demo', { isolation: { networkPolicies: false } })] }) });
    expect(screen.getAllByText('Open, look at it').length).toBe(2);
  });
});

describe('access', () => {
  it('makes a kubeconfig in a dialog and never stores it', async () => {
    answer(/hostedclusters\/demo\/kubeconfig$/, { kubeconfig: 'apiVersion: v1 # the file', expiresAt: '2026-12-17T20:00:00Z' });
    open('demo/access');
    fireEvent.click(screen.getByRole('button', { name: 'To look only' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Make the kubeconfig' }));
    expect(await screen.findByRole('button', { name: 'Save demo-viewer.kubeconfig' })).toBeTruthy();
    expect(requests.find(r => r.path.endsWith('/kubeconfig'))?.body).toEqual({ role: 'viewer', ttlSeconds: 28800 });
    expect(JSON.stringify({ ...window.localStorage })).not.toContain('the file');
  });

  it('gives a person access through the preview', async () => {
    open('demo/access');
    fireEvent.change(screen.getByRole('textbox', { name: 'User name' }), { target: { value: 'anna' } });
    fireEvent.click(screen.getByRole('button', { name: 'Give access' }));
    expect((await screen.findByRole('dialog')).textContent).toContain('They see this cluster here');
  });

  it('lists the cluster in Headlamp through the preview, and says that no credential goes there', async () => {
    open('demo/access');
    fireEvent.click(screen.getByRole('button', { name: 'List it in Headlamp' }));
    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain('Headlamp is given no credential');
    expect(dialog.textContent).toContain('listInHeadlamp: true');
  });

  it('opens a listed cluster in Headlamp, and says that Headlamp asks for a sign-in', () => {
    const lists = fixtureLists();
    const demo = lists.clusters.find(c => c.metadata.name === 'demo')!;
    demo.spec.access = { ...demo.spec.access, listInHeadlamp: true };
    const config = { ...CONFIG, status: { ...CONFIG.status, headlamp: { ...CONFIG.status!.headlamp!, clusters: ['demo'] } } };
    setHeadlampClusters([{ name: 'lab' }, { name: 'demo', server: 'https://kubernetes.default.svc/apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/demo/proxy' }]);
    open('demo/access', { data: fixtureData({ clusters: lists.clusters, config }) });
    expect(screen.getByRole('button', { name: 'Open it in Headlamp' })).toBeTruthy();
    expect(screen.getByText(/give the token you use for this cluster/)).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Take it off the list' })).toBeTruthy();
  });

  it('says where a cluster waits that Headlamp does not show yet', () => {
    const lists = fixtureLists();
    const demo = lists.clusters.find(c => c.metadata.name === 'demo')!;
    demo.spec.access = { ...demo.spec.access, listInHeadlamp: true };
    const config = { ...CONFIG, status: { ...CONFIG.status, headlamp: { ...CONFIG.status!.headlamp!, clusters: ['demo'] } } };
    open('demo/access', { data: fixtureData({ clusters: lists.clusters, config }) });
    expect(screen.getByText(/Headlamp does not mount that ConfigMap/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Open it in Headlamp' })).toBeNull();
  });

  it('a Cloister that keeps no list for Headlamp turns the switch off, with the reason', () => {
    const config = { ...CONFIG, status: { ...CONFIG.status, headlamp: undefined } };
    open('demo/access', { data: fixtureData({ config }) });
    expect((screen.getByRole('button', { name: 'List it in Headlamp' }) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe('the upgrade', () => {
  it('offers versions, says what happens and keeps pools back when asked', async () => {
    const dry = vi.fn();
    answer(/(hostedclusters\/demo|nodepools\/workers)$/, (path: string, init: { body?: string }) => {
      dry(path, JSON.parse(init.body ?? '[]'));
      return path.includes('nodepools') ? nodePool('demo', 'workers') : hostedCluster('demo');
    });
    open('demo/upgrade');
    expect(screen.getAllByRole('radio').map(r => (r as HTMLInputElement).closest('label')!.textContent)[0]).toContain('v1.35.0');
    expect(screen.getByText('The last etcd snapshot is 2 hours old.', { exact: false })).toBeTruthy();
    fireEvent.click(screen.getByRole('radio', { name: /Later, when I say so/ }));
    expect(screen.getByText('The nodes wait')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /^Review the upgrade to/ }));
    expect((await screen.findByRole('dialog')).textContent).toContain('Kubernetes cannot go back');
    fireEvent.click(screen.getByRole('button', { name: 'Validate' }));
    await waitFor(() => expect(dry.mock.calls.map(([p]) => String(p).split('/').slice(-2).join('/'))).toEqual(['nodepools/workers', 'hostedclusters/demo']));
  });

  it('stops while the cluster is being upgraded', () => {
    open('demo/upgrade', { data: fixtureData({ clusters: [hostedCluster('demo', {}, { phase: 'Upgrading' })] }) });
    expect(screen.getByText('It is being upgraded now')).toBeTruthy();
  });
});

describe('edit, events and YAML', () => {
  it('edit: nothing to save until something changes', () => {
    open('demo/edit');
    expect((screen.getByRole('button', { name: 'Review the change' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getAllByText('Nothing is changed yet').length).toBeGreaterThan(0);
  });

  it('edit: an administrator of one cluster reads what protects the host cluster, and cannot change it', async () => {
    allow(/^create hostedclusters\/$/);
    open('demo/edit');
    fireEvent.click(screen.getByRole('button', { name: /^Isolation/ }));
    expect(await screen.findByText('You can read this part, not change it')).toBeTruthy();
    expect(screen.getByLabelText('Quota: memory').closest('[inert]')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /^Add-ons/ }));
    expect(screen.getByRole('checkbox', { name: /^Metrics server/ }).closest('[inert]')).toBeNull();
  });

  it('edit: the switch that lists the cluster in Headlamp is with the people', () => {
    open('demo/edit');
    fireEvent.click(screen.getByRole('button', { name: /^People/ }));
    fireEvent.click(screen.getByRole('checkbox', { name: /^List it in Headlamp/ }));
    expect(screen.getByRole('button', { name: /^People.*listed in Headlamp/ })).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Review the change' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('edit: the switch of Headlamp is told as what it is, not as a change of access', () => {
    const before = hostedCluster('demo', { access: { viewers: [{ kind: 'User', name: 'ann' }] } });
    const on = hostedCluster('demo', { access: { viewers: [{ kind: 'User', name: 'ann' }], listInHeadlamp: true } });
    expect(editEffects(before, on)).toEqual(["Headlamp shows it in its own list of clusters within a minute. Headlamp is given no credential, and nobody's rights change."]);
    expect(editEffects(on, before)).toEqual(["It leaves Headlamp's list of clusters within a minute. Nobody's rights change."]);
    expect(editEffects(before, hostedCluster('demo'))).toEqual(['Access changes at once. Kubeconfigs given out before keep working until they end.']);
  });

  it('edit: who can create clusters changes those parts too, and limits the Services with an address', () => {
    open('demo/edit');
    fireEvent.click(screen.getByRole('button', { name: /^Isolation/ }));
    expect(screen.queryByText('You can read this part, not change it')).toBeNull();
    expect(screen.getByText('Other networks for its node VMs')).toBeTruthy();
    expect(screen.getByText('Runtime classes for its node pods')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /^Add-ons/ }));
    expect(screen.queryByText('Services with an address, at most')).toBeNull();
    fireEvent.click(screen.getByRole('checkbox', { name: /^Load balancer/ }));
    expect((screen.getByRole('spinbutton', { name: 'Services with an address, at most' }) as HTMLInputElement).value).toBe('10');
  });

  it('events: warnings from both namespaces and the cluster itself', async () => {
    const ev = (name: string, type: string, message: string) => ({ metadata: { name, namespace: 'cloister-demo', uid: name }, type, reason: 'X', message, lastTimestamp: '2026-12-17T11:50:00Z', involvedObject: { kind: 'Pod', name: 'demo-etcd-0' } });
    answer(/events$/, (path: string) => list('Event', path.includes('/cloister-demo/') ? [ev('a', 'Warning', 'Back-off restarting'), ev('b', 'Normal', 'Pulled image')] : []));
    open('demo/events');
    expect(await screen.findByText('Back-off restarting')).toBeTruthy();
    fireEvent.click(screen.getByRole('checkbox', { name: 'Warnings only' }));
    expect(screen.queryByText('Pulled image')).toBeNull();
  });

  it('YAML: without bookkeeping, and editable', async () => {
    open('demo/yaml');
    expect(screen.getByLabelText('HostedCluster demo').textContent).toContain('kubernetesVersion: v1.34.2');
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }));
    expect(screen.getByRole('textbox', { name: 'Spec of the cluster' })).toBeTruthy();
  });
});
