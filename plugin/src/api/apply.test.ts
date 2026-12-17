// Secrets are written blind and never PUT: created, or (when they exist) a
// merge patch of the typed keys only, so the Secret's other keys, labels and
// owners stay (a Helm Secret holding the keys of two locations keeps both).

const calls = vi.hoisted(() => ({ list: [] as { method: string; path: string; body: unknown; query?: Record<string, string> }[], answer: (() => ({})) as (method: string, path: string) => unknown }));

vi.mock('./client', () => {
  const rec = (method: string) => async (path: string, body?: unknown, query?: Record<string, string>) => {
    calls.list.push({ method, path, body, query });
    const a = calls.answer(method, path);
    if (a instanceof Error) throw a;
    return a;
  };
  return {
    DRY_RUN: { dryRun: 'All' },
    kpost: rec('POST'),
    kput: rec('PUT'),
    kmerge: rec('MERGE'),
    kjsonpatch: rec('JSONPATCH'),
    kdelete: (path: string, _b?: unknown, query?: Record<string, string>) => rec('DELETE')(path, undefined, query),
    objPath: (apiVersion: string, plural: string, name?: string, namespace?: string) => `/${apiVersion.includes('/') ? 'apis' : 'api'}/${apiVersion}${namespace ? `/namespaces/${namespace}` : ''}/${plural}${name ? `/${name}` : ''}`,
  };
});
vi.mock('./resources', () => ({ KINDS: { Secret: { apiVersion: 'v1', plural: 'secrets', namespaced: true } } }));

import { applyChange, secretExists, writeSecretKeys } from './apply';

const conflict = () => Object.assign(new Error('Conflict - already exists'), { status: 409 });
const secret = {
  apiVersion: 'v1',
  kind: 'Secret',
  type: 'Opaque',
  metadata: { name: 'bmc', namespace: 'cloister-system', labels: { 'cloister.magesgate.com/made-by': 'cloister' } },
  stringData: { username: '[default]\nusername=a\n' },
};

beforeEach(() => {
  calls.list = [];
  calls.answer = () => ({});
});

describe('writeSecretKeys', () => {
  it('creates a Secret that does not exist', async () => {
    expect(await writeSecretKeys(secret)).toBe('created');
    expect(calls.list.map(c => `${c.method} ${c.path}`)).toEqual(['POST /api/v1/namespaces/cloister-system/secrets']);
  });

  it('on 409, a merge patch of the typed key only: no metadata, never a PUT', async () => {
    calls.answer = m => (m === 'POST' ? conflict() : { data: { username: 'x', vsl: 'y' } });
    expect(await writeSecretKeys(secret)).toBe('replaced');
    expect(calls.list.map(c => `${c.method} ${c.path}`)).toEqual(['POST /api/v1/namespaces/cloister-system/secrets', 'MERGE /api/v1/namespaces/cloister-system/secrets/bmc']);
    expect(calls.list[1].body).toEqual({ stringData: { username: '[default]\nusername=a\n' } });
    expect(calls.list.some(c => c.method === 'PUT')).toBe(false);
  });

  it('a Secret known to exist is patched at once', async () => {
    await writeSecretKeys(secret, false, true);
    expect(calls.list.map(c => c.method)).toEqual(['MERGE']);
  });

  it('a dry run stays a dry run on both paths', async () => {
    calls.answer = m => (m === 'POST' ? conflict() : {});
    await writeSecretKeys(secret, true);
    expect(calls.list.map(c => c.query)).toEqual([{ dryRun: 'All' }, { dryRun: 'All' }]);
  });

  it('another error is thrown, nothing patched', async () => {
    calls.answer = () => Object.assign(new Error('Forbidden - no'), { status: 403 });
    await expect(writeSecretKeys(secret)).rejects.toThrow('Forbidden');
    expect(calls.list.map(c => c.method)).toEqual(['POST']);
  });

  it('applyChange never PUTs a Secret either', async () => {
    calls.answer = m => (m === 'POST' ? conflict() : {});
    await applyChange('update', secret);
    expect(calls.list.map(c => c.method)).toEqual(['POST', 'MERGE']);
  });
});

describe('secretExists (a dry-run create: nothing read, nothing stored)', () => {
  it('409: it exists', async () => {
    calls.answer = () => conflict();
    expect(await secretExists('bmc', 'cloister-system')).toBe(true);
    expect(calls.list[0]).toEqual({ method: 'POST', path: '/api/v1/namespaces/cloister-system/secrets', body: { apiVersion: 'v1', kind: 'Secret', metadata: { name: 'bmc', namespace: 'cloister-system' } }, query: { dryRun: 'All' } });
  });

  it('created (dry run): it does not', async () => {
    expect(await secretExists('new', 'cloister-system')).toBe(false);
  });

  it('refused: Cloister cannot tell', async () => {
    calls.answer = () => Object.assign(new Error('Forbidden'), { status: 403 });
    expect(await secretExists('x', 'cloister-system')).toBeNull();
  });
});
