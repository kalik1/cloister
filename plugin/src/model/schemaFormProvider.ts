/*
 * Adding a node provider: reading the YAML a person pastes, saying what is
 * wrong with it before the API server does, and two starters for clouds.
 * An external provider is a Cluster API infrastructure provider somebody
 * installed plus one NodeProvider object: no code here, nor in the operator.
 */

import yaml from 'js-yaml';
import { FieldProblem } from './poolSpec';
import { Schema, schemaProblems } from './schemaForm';
import { API_VERSION, NodeProvider, TemplateSpec } from './types';

/** The one NodeProvider of a YAML text, or why there is none. */
export function parseProvider(text: string): { provider: NodeProvider; error: null } | { provider: null; error: string } {
  const no = (error: string) => ({ provider: null, error });
  if (!text.trim()) return no('Paste the YAML of a NodeProvider, or start from an example.');
  let docs: unknown[];
  try {
    docs = yaml.loadAll(text).filter(d => d !== null && d !== undefined);
  } catch (e) {
    return no(`Not valid YAML: ${(e as Error).message.split('\n')[0]}`);
  }
  if (docs.length > 1) return no(`${docs.length} objects: add one provider at a time.`);
  const o = docs[0] as NodeProvider;
  if (!o || typeof o !== 'object' || Array.isArray(o)) return no('This is not a Kubernetes object.');
  if (o.kind !== 'NodeProvider' || o.apiVersion !== API_VERSION) return no(`This is ${o.kind ? `a ${o.kind} of ${o.apiVersion ?? 'an unknown version'}` : 'not a NodeProvider'}. A provider has kind NodeProvider and apiVersion ${API_VERSION}.`);
  return { provider: { ...o, metadata: { ...(o.metadata ?? {}), name: o.metadata?.name ?? '' }, spec: o.spec ?? ({} as NodeProvider['spec']) }, error: null };
}

/** Every text of a value, with its path. */
function textsOf(v: unknown, path: string): { path: string; text: string }[] {
  if (typeof v === 'string') return [{ path, text: v }];
  if (Array.isArray(v)) return v.flatMap((x, i) => textsOf(x, `${path}[${i}]`));
  if (v && typeof v === 'object') return Object.entries(v).flatMap(([k, x]) => textsOf(x, `${path}.${k}`));
  return [];
}

const CLUSTER_KEYS = ['name', 'version', 'podCIDR', 'serviceCIDR', 'endpointHost', 'endpointPort'];
const POOL_KEYS = ['name', 'version'];

/** What is wrong with the {{ }} of one text (operator/internal/core/template.go: an unknown key is an error there). */
function expressionProblems(text: string, ofCluster: boolean, schema: Schema | undefined): string[] {
  if ((text.match(/\{\{/g) ?? []).length !== (text.match(/\}\}/g) ?? []).length) return [`"${text}" opens a template and does not close it.`];
  const out: string[] = [];
  for (const [, inner] of text.matchAll(/\{\{(.*?)\}\}/g)) {
    for (const [, root, key] of inner.matchAll(/(?<![\w)])\.([A-Z]\w*)(?:\.(\w+))?/g)) {
      const prop = key ? schema?.properties?.[key] : undefined;
      if (root === 'Cluster') {
        if (!key || !CLUSTER_KEYS.includes(key)) out.push(`.Cluster has ${CLUSTER_KEYS.join(', ')}: write it as {{ .Cluster.name }}.`);
      } else if (root === 'Pool') {
        if (ofCluster) out.push('The cluster template belongs to no pool: .Pool is not there.');
        else if (!key || !POOL_KEYS.includes(key)) out.push(`.Pool has ${POOL_KEYS.join(' and ')}.`);
      } else if (root === 'Parameters') {
        if (ofCluster) out.push('The cluster template belongs to no pool, so it has no parameters: write the value itself.');
        else if (key && !prop) out.push(`It uses the parameter ${key}, which parametersSchema does not have.`);
        else if (key && prop && prop.default === undefined && !(schema?.required ?? []).includes(key)) out.push(`The parameter ${key} is neither required nor has a default: a pool without it could not be made.`);
      } else if (root !== 'Namespace') out.push(`.${root} is unknown: use .Cluster, .Pool, .Parameters or .Namespace.`);
    }
  }
  return out;
}

function templateProblems(field: string, t: TemplateSpec | undefined, schema: Schema | undefined): FieldProblem[] {
  if (!t) return [{ field, text: 'An external provider needs it: Cloister makes the cloud objects of a cluster from it.' }];
  const out: FieldProblem[] = [];
  if (!/^[a-z0-9.-]+\/v[a-z0-9]+$/.test(t.apiVersion ?? '')) out.push({ field: `${field}.apiVersion`, text: 'The group and version, as infrastructure.cluster.x-k8s.io/v1beta2.' });
  if (!t.kind) out.push({ field: `${field}.kind`, text: 'Name the kind.' });
  if (!t.spec || typeof t.spec !== 'object') out.push({ field: `${field}.spec`, text: 'The spec of the object, with templates where a value comes from the pool.' });
  for (const { path, text } of textsOf(t.spec, `${field}.spec`)) for (const p of expressionProblems(text, field === 'spec.clusterTemplate', schema)) out.push({ field: path, text: p });
  return out;
}

const LEVELS = ['Machine', 'VirtualMachine', 'SharedKernel', 'External'];

export function providerProblems(p: NodeProvider, taken: string[] = []): FieldProblem[] {
  const s = p.spec;
  const out: FieldProblem[] = [];
  const say = (field: string, text: string, warn = false) => out.push({ field, text, ...(warn ? { warn } : {}) });
  const name = p.metadata.name;
  if (!/^[a-z0-9]([-a-z0-9]{0,38}[a-z0-9])?$/.test(name)) say('metadata.name', name ? 'At most 40 lower case letters, digits and "-".' : 'Give it a name: pools say it in spec.provider.');
  else if (taken.includes(name)) say('metadata.name', `There is a provider named ${name}.`);
  if (!s.displayName) say('spec.displayName', 'The name people read.');
  if (s.type !== 'ClusterAPI') say('spec.type', 'A provider you add has type ClusterAPI. BuiltIn ones come with Cloister.');
  if (!LEVELS.includes(s.isolation?.level)) say('spec.isolation.level', `What separates its nodes from this cluster: ${LEVELS.join(', ')}. A cloud is External.`);
  if (s.docsURL && !/^https?:\/\//.test(s.docsURL)) say('spec.docsURL', 'An address that starts with https://.');
  const schema = s.parametersSchema as Schema | undefined;
  for (const x of schemaProblems(schema)) say(`spec.parametersSchema${x.path ? `.${x.path}` : ''}`, x.text, /no type/.test(x.text));
  if (!schema) say('spec.parametersSchema', 'Without it a pool has no settings, and the form is empty.', true);
  if (s.type === 'ClusterAPI') {
    out.push(...templateProblems('spec.clusterTemplate', s.clusterTemplate, schema), ...templateProblems('spec.machineTemplate', s.machineTemplate, schema));
    const named = new Set((s.requirements ?? []).map(r => r.kind));
    for (const t of [s.clusterTemplate, s.machineTemplate]) if (t?.kind && !named.has(t.kind)) say('spec.requirements', `Add ${t.kind}: then Cloister can say when it is missing.`, true);
  }
  return out;
}

export interface Starter {
  id: string;
  title: string;
  text: string;
  docs: string;
  yaml: string;
}

export const STARTERS: Starter[] = [
  {
    id: 'aws',
    title: 'Amazon Web Services',
    text: 'Nodes are EC2 instances, made by the Cluster API provider for AWS.',
    docs: 'https://cluster-api-aws.sigs.k8s.io',
    yaml: `# A starting point: check the fields against the version of the provider you run.
apiVersion: ${API_VERSION}
kind: NodeProvider
metadata:
  name: aws
spec:
  displayName: Amazon Web Services
  description: Nodes are EC2 instances.
  icon: mdi:aws
  docsURL: https://cluster-api-aws.sigs.k8s.io
  type: ClusterAPI
  isolation:
    level: External
    summary: The nodes run in your AWS account.
  requirements:
    - apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
      kind: AWSCluster
      reason: Install the Cluster API provider for AWS (clusterctl init --infrastructure aws).
    - apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
      kind: AWSMachineTemplate
      reason: Install the Cluster API provider for AWS.
  clusterTemplate:
    apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
    kind: AWSCluster
    spec:
      # Of the whole cluster, so no pool setting: one provider per region.
      region: eu-west-1
      # The control plane runs in this cluster: AWS makes no load balancer for it.
      controlPlaneLoadBalancer:
        loadBalancerType: disabled
  machineTemplate:
    apiVersion: infrastructure.cluster.x-k8s.io/v1beta2
    kind: AWSMachineTemplate
    spec:
      template:
        spec:
          instanceType: "{{ .Parameters.instanceType }}"
          iamInstanceProfile: "{{ .Parameters.iamInstanceProfile }}"
          sshKeyName: "{{ .Parameters.sshKeyName }}"
          rootVolume:
            size: "{{ json .Parameters.diskSize }}"
            type: gp3
  parametersSchema:
    type: object
    required: [instanceType]
    properties:
      instanceType:
        type: string
        title: Instance type
        description: The size of each node, as t3.large (2 CPUs, 8 GiB).
        default: t3.large
      diskSize:
        type: integer
        title: Disk
        description: Size of the root volume.
        default: 40
        minimum: 20
        x-cloister-unit: GB
      iamInstanceProfile:
        type: string
        title: IAM instance profile
        description: What the instances may do in AWS.
        default: nodes.cluster-api-provider-aws.sigs.k8s.io
        x-cloister-advanced: true
      sshKeyName:
        type: string
        title: SSH key pair
        description: An EC2 key pair, to sign in to the nodes. Empty for none.
        default: ""
        x-cloister-advanced: true
`,
  },
  {
    id: 'gcp',
    title: 'Google Cloud',
    text: 'Nodes are Compute Engine instances, made by the Cluster API provider for GCP.',
    docs: 'https://cluster-api-gcp.sigs.k8s.io',
    yaml: `# A starting point: check the fields against the version of the provider you run.
apiVersion: ${API_VERSION}
kind: NodeProvider
metadata:
  name: gcp
spec:
  displayName: Google Cloud
  description: Nodes are Compute Engine instances.
  icon: mdi:google-cloud
  docsURL: https://cluster-api-gcp.sigs.k8s.io
  type: ClusterAPI
  isolation:
    level: External
    summary: The nodes run in your Google Cloud project.
  requirements:
    - apiVersion: infrastructure.cluster.x-k8s.io/v1beta1
      kind: GCPCluster
      reason: Install the Cluster API provider for GCP (clusterctl init --infrastructure gcp).
    - apiVersion: infrastructure.cluster.x-k8s.io/v1beta1
      kind: GCPMachineTemplate
      reason: Install the Cluster API provider for GCP.
  clusterTemplate:
    apiVersion: infrastructure.cluster.x-k8s.io/v1beta1
    kind: GCPCluster
    spec:
      # Of the whole cluster, so no pool settings: one provider per project and region.
      project: my-project
      region: europe-west1
      network:
        name: default
  machineTemplate:
    apiVersion: infrastructure.cluster.x-k8s.io/v1beta1
    kind: GCPMachineTemplate
    spec:
      template:
        spec:
          instanceType: "{{ .Parameters.instanceType }}"
          image: "{{ .Parameters.image }}"
          rootDeviceSize: "{{ json .Parameters.diskSize }}"
          preemptible: "{{ json .Parameters.spot }}"
  parametersSchema:
    type: object
    required: [instanceType, image]
    properties:
      instanceType:
        type: string
        title: Machine type
        description: The size of each node, as e2-standard-2 (2 CPUs, 8 GiB).
        default: e2-standard-2
      image:
        type: string
        title: Image
        description: An image built with image-builder, as projects/<project>/global/images/<name>.
      diskSize:
        type: integer
        title: Disk
        default: 40
        minimum: 20
        x-cloister-unit: GB
      spot:
        type: boolean
        title: Spot instances
        description: Cheaper, but Google Cloud may stop them at any time.
        default: false
        x-cloister-advanced: true
`,
  },
];
