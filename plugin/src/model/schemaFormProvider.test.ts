import { blocking } from './poolSpec';
import { validate, withDefaults } from './schemaForm';
import { parseProvider, providerProblems, STARTERS } from './schemaFormProvider';
import { NodeProvider } from './types';

const base = (o: Partial<NodeProvider['spec']> = {}): NodeProvider => ({ ...parseProvider(STARTERS[0].yaml).provider!, spec: { ...parseProvider(STARTERS[0].yaml).provider!.spec, ...o } });

describe('reading a provider', () => {
  it.each<[string, RegExp]>([
    ['', /Paste/],
    ['a: [', /Not valid YAML/],
    ['a: 1\n---\nb: 1', /2 objects/],
    ['just text', /not a Kubernetes object/],
    ['kind: Pod\napiVersion: v1', /a Pod of v1/],
    ['a: 1', /not a NodeProvider/],
  ])('%j', (text, re) => expect(parseProvider(text).error).toMatch(re));
});

describe('the starters', () => {
  it.each(STARTERS.map(s => [s.id, s] as const))('%s is complete: no problem at all, and its defaults pass its own schema', (id, s) => {
    const { provider, error } = parseProvider(s.yaml);
    expect(error).toBeNull();
    expect(providerProblems(provider!)).toEqual([]);
    const values = withDefaults(provider!.spec.parametersSchema, id === 'gcp' ? { image: 'x' } : {});
    expect(validate(provider!.spec.parametersSchema, values)).toEqual([]);
  });
});

describe('what is wrong with a provider', () => {
  it.each<[string, Partial<NodeProvider['spec']>, string, RegExp]>([
    ['no name for people', { displayName: '' }, 'spec.displayName', /people/],
    ['built in', { type: 'BuiltIn' }, 'spec.type', /ClusterAPI/],
    ['no isolation', { isolation: {} as any }, 'spec.isolation.level', /External/],
    ['no machine template', { machineTemplate: undefined }, 'spec.machineTemplate', /needs it/],
    ['a parameter that does not exist', { machineTemplate: { apiVersion: 'a/v1', kind: 'AWSMachineTemplate', spec: { x: ['{{ .Parameters.size }}'] } } }, 'spec.machineTemplate.spec.x[0]', /parameter size/],
    ['a template left open', { machineTemplate: { apiVersion: 'a/v1', kind: 'AWSMachineTemplate', spec: { x: '{{ .Parameters.diskSize' } } }, 'spec.machineTemplate.spec.x', /does not close/],
    ['a pool setting in the cluster', { clusterTemplate: { apiVersion: 'a/v1', kind: 'AWSCluster', spec: { region: '{{ .Parameters.region }}' } } }, 'spec.clusterTemplate.spec.region', /no parameters/],
    ['the cluster as a name', { clusterTemplate: { apiVersion: 'a/v1', kind: 'AWSCluster', spec: { tag: '{{ .Cluster }}' } } }, 'spec.clusterTemplate.spec.tag', /Cluster\.name/],
    ['an optional parameter without a default', { parametersSchema: { type: 'object', properties: { instanceType: { type: 'string' } } } }, 'spec.machineTemplate.spec.template.spec.instanceType', /neither required/],
    ['an unknown root', { machineTemplate: { apiVersion: 'a/v1', kind: 'AWSMachineTemplate', spec: { x: 'a{{ .Values.x }}' } } }, 'spec.machineTemplate.spec.x', /Values is unknown/],
    ['a schema with an unknown type', { parametersSchema: { type: 'object', properties: { instanceType: { type: 'text' } } } }, 'spec.parametersSchema.instanceType', /not a type/],
  ])('%s', (_n, spec, field, re) => expect(blocking(providerProblems(base(spec))).find(p => p.field === field)?.text).toMatch(re));
  it('a name taken, and requirements left out (a warning)', () => {
    expect(providerProblems(base(), ['aws'])[0].text).toMatch(/There is a provider named aws/);
    const p = providerProblems(base({ requirements: [] }));
    expect(p.map(x => [x.field, x.warn])).toEqual([['spec.requirements', true], ['spec.requirements', true]]);
  });
});
