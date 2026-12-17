import { compilePattern, formFields, getAt, keyWords, problemAt, quantityProblem, Schema, schemaProblems, setAt, summaryRows, validate, valueWords, widgetOf, withDefaults } from './schemaForm';

// A schema as an AWS provider would carry it: every kind of field in one place.
const aws: Schema = {
  type: 'object',
  required: ['instanceType', 'sshKeyName'],
  properties: {
    spot: { type: 'boolean', title: 'Spot instances', default: false, 'x-cloister-advanced': true },
    instanceType: { type: 'string', title: 'Instance type', default: 't3.large', pattern: '^[a-z0-9]+\\.[a-z0-9]+$' },
    sshKeyName: { type: 'string', minLength: 1 },
    rootVolume: {
      type: 'object',
      required: ['size'],
      properties: {
        size: { type: 'integer', minimum: 8, maximum: 16384, default: 40, 'x-cloister-unit': 'GB' },
        type: { type: 'string', enum: ['gp3', 'io2'], default: 'gp3', 'x-cloister-enum-titles': { gp3: 'General purpose' } },
      },
    },
    tags: { type: 'object', additionalProperties: { type: 'string', maxLength: 5 } },
    zones: { type: 'array', items: { type: 'string', pattern: '^eu-' }, maxItems: 2 },
    disks: { type: 'array', items: { type: 'object', required: ['size'], properties: { size: { type: 'string', 'x-cloister-widget': 'quantity' } } } },
    raw: { 'x-kubernetes-preserve-unknown-fields': true },
  },
};

describe('labels', () => {
  it.each([
    ['diskSize', 'Disk size'],
    ['dedicatedCPU', 'Dedicated CPU'],
    ['minCPUs', 'Min CPUs'],
    ['storageClassName', 'Storage class name'],
    ['iamInstanceProfile', 'IAM instance profile'],
    ['sshUser', 'SSH user'],
    ['dnsServers', 'DNS servers'],
    ['a_b-c', 'A b c'],
  ])('%s reads %s', (k, w) => expect(keyWords(k)).toBe(w));
  it('says values in words', () => {
    expect([undefined, '', true, false, ['a', 'b'], [], { a: 1 }, {}].map(valueWords)).toEqual(['not set', 'not set', 'Yes', 'No', 'a, b', 'none', 'a=1', 'none']);
  });
});

describe('widgets', () => {
  it.each<[Schema, string]>([
    [{ type: 'string' }, 'string'],
    [{ type: 'string', 'x-cloister-widget': 'storageClass' }, 'storageClass'],
    [{ type: 'integer', 'x-cloister-widget': 'storageClass' }, 'number'],
    [{ type: 'string', 'x-cloister-widget': 'made-up' }, 'string'],
    [{ type: 'string', enum: ['a'] }, 'enum'],
    [{ enum: [1, 2] }, 'enum'],
    [{ 'x-kubernetes-int-or-string': true }, 'intOrString'],
    [{ type: 'object', additionalProperties: { type: 'string' }, 'x-cloister-widget': 'hostSelector' }, 'hostSelector'],
    [{ type: 'object', additionalProperties: { type: 'string' } }, 'map'],
    [{ type: 'object', additionalProperties: { type: 'integer' } }, 'yaml'],
    [{ type: 'array', items: { type: 'string' } }, 'stringList'],
    [{ type: 'array', items: { type: 'object', properties: { a: { type: 'string' } } } }, 'objectList'],
    [{ type: 'array', items: { type: 'integer' } }, 'yaml'],
    [{ oneOf: [] }, 'yaml'],
    [{ type: 'object' }, 'yaml'],
  ])('%j is drawn as %s', (s, w) => expect(widgetOf(s)).toBe(w));
});

describe('fields', () => {
  it('puts required fields first, keeps the written order, and nests objects', () => {
    const f = formFields(aws);
    expect(f.map(x => x.key)).toEqual(['instanceType', 'sshKeyName', 'spot', 'rootVolume', 'tags', 'zones', 'disks', 'raw']);
    expect(f.find(x => x.key === 'rootVolume')?.children?.map(x => [x.path.join('.'), x.widget])).toEqual([
      ['rootVolume.size', 'number'],
      ['rootVolume.type', 'enum'],
    ]);
    expect(f.find(x => x.key === 'spot')?.advanced).toBe(true);
    expect(f.find(x => x.key === 'rootVolume')?.children?.[1].options?.map(o => o.label)).toEqual(['General purpose', 'io2']);
  });
  it('x-cloister-order wins, and a required field is never hidden under More settings', () => {
    const f = formFields({ type: 'object', required: ['b'], properties: { a: { type: 'string' }, b: { type: 'string', 'x-cloister-advanced': true }, c: { type: 'string', 'x-cloister-order': 1 } } });
    expect(f.map(x => x.key)).toEqual(['c', 'b', 'a']);
    expect(f[1].advanced).toBe(false);
  });
  it('no schema, no fields', () => expect(formFields(undefined)).toEqual([]));
});

describe('values', () => {
  it('sets and removes nested values without touching the original', () => {
    const v = { rootVolume: { size: 10 }, spot: true };
    expect(setAt(v, ['rootVolume', 'type'], 'io2')).toEqual({ rootVolume: { size: 10, type: 'io2' }, spot: true });
    expect(setAt(v, ['rootVolume', 'size'], undefined)).toEqual({ spot: true });
    expect(v).toEqual({ rootVolume: { size: 10 }, spot: true });
    expect(getAt(v, ['rootVolume', 'size'])).toBe(10);
    expect(getAt(v, ['spot', 'x'])).toBeUndefined();
  });
  it('fills defaults at every depth, and keeps what is set', () => {
    expect(withDefaults(aws, { rootVolume: { type: 'io2' } })).toMatchObject({ instanceType: 't3.large', spot: false, rootVolume: { size: 40, type: 'io2' } });
    expect(withDefaults(aws, {})).toMatchObject({ rootVolume: { size: 40, type: 'gp3' } });
    expect(withDefaults(aws, { spot: true })).toMatchObject({ spot: true });
  });
  it('summarises set values and defaults, and shows parameters the schema does not know', () => {
    const rows = summaryRows(aws, { rootVolume: { size: 80 }, old: 1 });
    expect(rows.find(r => r.path === 'rootVolume.size')).toEqual({ label: 'Root volume: Size', words: '80 GB', isDefault: false, path: 'rootVolume.size' });
    expect(rows.find(r => r.path === 'rootVolume.type')).toMatchObject({ words: 'General purpose', isDefault: true });
    expect(rows.find(r => r.path === 'old')).toMatchObject({ label: 'old', words: '1' });
  });
});

describe('validation', () => {
  const ok = { sshKeyName: 'me' };
  it('accepts a good value, and a required field with a default left out', () => expect(validate(aws, ok)).toEqual([]));
  it.each<[unknown, string, RegExp]>([
    [{}, 'sshKeyName', /Fill this in/],
    [{ sshKeyName: '' }, 'sshKeyName', /Fill this in/],
    [{ ...ok, instanceType: 'T3' }, 'instanceType', /must match/],
    [{ ...ok, rootVolume: { size: 4 } }, 'rootVolume.size', /At least 8/],
    [{ ...ok, rootVolume: { size: 10.5 } }, 'rootVolume.size', /whole number/],
    [{ ...ok, rootVolume: { size: '40' } }, 'rootVolume.size', /A number/],
    [{ ...ok, rootVolume: { size: 40, type: 'sc1' } }, 'rootVolume.type', /One of gp3, io2/],
    [{ ...ok, tags: { a: 'toolong' } }, 'tags.a', /At most 5/],
    [{ ...ok, zones: ['eu-1', 'us-1'] }, 'zones[1]', /must match/],
    [{ ...ok, zones: ['eu-1', 'eu-2', 'eu-3'] }, 'zones', /At most 2/],
    [{ ...ok, disks: [{ size: '10 gigs' }] }, 'disks[0].size', /4Gi/],
    [{ ...ok, disks: [{}] }, 'disks[0].size', /Fill/],
    [{ ...ok, spot: 'yes' }, 'spot', /Yes or no/],
    [{ ...ok, nope: 1 }, 'nope', /no setting named nope/],
    [{ ...ok, spot: null }, 'spot', /Empty/],
  ])('%j: %s', (v, path, words) => {
    const p = validate(aws, v);
    expect(p).toHaveLength(1);
    expect(p[0].path).toBe(path);
    expect(p[0].text).toMatch(words);
  });
  it('exclusive bounds, multiples, int-or-string, unknown fields allowed when the schema says so', () => {
    expect(validate({ type: 'number', minimum: 1, exclusiveMinimum: true }, 1)[0].text).toMatch(/More than 1/);
    expect(validate({ type: 'number', exclusiveMaximum: 5 }, 5)[0].text).toMatch(/Less than 5/);
    expect(validate({ type: 'integer', multipleOf: 2 }, 3)[0].text).toMatch(/multiple of 2/);
    expect(validate({ 'x-kubernetes-int-or-string': true, pattern: '^\\d+%$' }, '25%')).toEqual([]);
    expect(validate({ 'x-kubernetes-int-or-string': true }, true)).toHaveLength(1);
    expect(validate({ type: 'object', properties: { a: { type: 'string' } }, 'x-kubernetes-preserve-unknown-fields': true }, { b: 1 })).toEqual([]);
  });
  it('an empty optional text means the default, whatever its pattern', () => {
    expect(validate({ type: 'object', properties: { q: { type: 'string', 'x-cloister-widget': 'quantity' }, p: { type: 'string', pattern: '^x' } } }, { q: '', p: '' })).toEqual([]);
  });
  it('a problem deep inside shows on its field', () => {
    const p = validate(aws, { ...ok, disks: [{}] });
    expect(problemAt(p, ['disks'])).toMatch(/Fill/);
    expect(problemAt(p, ['zones'])).toBeNull();
  });
  it.each([
    ['4Gi', true],
    ['500m', true],
    ['2', true],
    ['1e3', true],
    ['4 GB', false],
    ['-1', false],
    ['', false],
  ])('quantity %s: %s', (q, good) => expect(quantityProblem(q) === null).toBe(good));
});

describe('a provider schema checked for its author', () => {
  it('a good schema has no problem', () => {
    expect(schemaProblems({ type: 'object', properties: { a: { type: 'string', default: 'x' } } })).toEqual([]);
    expect(schemaProblems(undefined)).toEqual([]);
  });
  it.each<[unknown, string, RegExp]>([
    [[], '', /is an object/],
    [{ type: 'string' }, '', /type object/],
    [{ type: 'object', properties: { a: { type: 'int' } } }, 'a', /not a type/],
    [{ type: 'object', properties: { a: {} } }, 'a', /no type/],
    [{ type: 'object', properties: { a: { type: 'string', pattern: '(' } } }, 'a', /regular expression/],
    [{ type: 'object', properties: { a: { type: 'string', 'x-cloister-widget': 'disk' } } }, 'a', /unknown/],
    [{ type: 'object', required: ['b'], properties: { a: { type: 'string' } } }, 'b', /not among/],
    [{ type: 'object', properties: { a: { type: 'integer', minimum: 5, default: 1 } } }, 'a', /default.*At least 5/],
    [{ type: 'object', properties: { a: { type: 'array' } } }, 'a', /items/],
  ])('%j', (s, path, words) => {
    const p = schemaProblems(s);
    expect(p).toHaveLength(1);
    expect(p[0].path).toBe(path);
    expect(p[0].text).toMatch(words);
  });
  it('a pattern only the API server can read is skipped, not failed', () => {
    expect(compilePattern('(?i)abc')).toBeNull();
    expect(validate({ type: 'string', pattern: '(?i)abc' }, 'zzz')).toEqual([]);
  });
});
