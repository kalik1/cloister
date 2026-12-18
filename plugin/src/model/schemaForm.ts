/*
 * The form engine of node providers: an OpenAPI v3 schema
 * (NodeProvider.spec.parametersSchema) becomes a list of fields and a
 * validator for NodePool.spec.parameters. Nothing here knows a provider:
 * an AWS or GCP NodeProvider gets its whole form from its schema, with no
 * code in this console.
 *
 * Read from the schema: type, title, description, default, enum, minimum,
 * maximum, exclusive bounds, multipleOf, pattern, lengths, required,
 * nested objects, maps, arrays, x-kubernetes-int-or-string,
 * x-kubernetes-preserve-unknown-fields, and the hints
 *   x-cloister-widget        storageClass, network, runtimeClass, quantity, image,
 *                            hostSelector, text, secretName, yaml
 *   x-cloister-order         a number: smaller comes first
 *   x-cloister-advanced      true: under "More settings"
 *   x-cloister-enum-titles   words for enum values
 *   x-cloister-placeholder, x-cloister-unit
 *
 * A value left out stays out of the object: the default is shown, not
 * written, so a provider can change its default later. What the engine
 * cannot draw (oneOf, mixed arrays) becomes a YAML box, never a missing
 * field.
 */

import { parseQuantity } from './format';

export interface Schema {
  type?: string;
  format?: string;
  title?: string;
  description?: string;
  default?: unknown;
  enum?: unknown[];
  minimum?: number;
  maximum?: number;
  exclusiveMinimum?: boolean | number;
  exclusiveMaximum?: boolean | number;
  multipleOf?: number;
  pattern?: string;
  minLength?: number;
  maxLength?: number;
  minItems?: number;
  maxItems?: number;
  minProperties?: number;
  maxProperties?: number;
  required?: string[];
  properties?: Record<string, Schema>;
  additionalProperties?: boolean | Schema;
  items?: Schema;
  nullable?: boolean;
  [k: string]: unknown;
}

export type Widget =
  | 'string'
  | 'text'
  | 'number'
  | 'boolean'
  | 'enum'
  | 'quantity'
  | 'storageClass'
  | 'network'
  | 'runtimeClass'
  | 'image'
  | 'secretName'
  | 'intOrString'
  | 'stringList'
  | 'objectList'
  | 'map'
  | 'hostSelector'
  | 'object'
  | 'yaml';

export interface FormField {
  /** Where the value lives in the parameters, as ["network", "subnet"]. */
  path: string[];
  key: string;
  label: string;
  help?: string;
  widget: Widget;
  required: boolean;
  /** The default in the schema (shown, not written). */
  fallback?: unknown;
  options?: { value: unknown; label: string }[];
  placeholder?: string;
  unit?: string;
  advanced: boolean;
  /** Fields of a nested object. */
  children?: FormField[];
  schema: Schema;
}

export interface SchemaProblem {
  /** Dotted path with indexes: "disks[0].size". */
  path: string;
  text: string;
}

export type Values = Record<string, unknown>;

/* ---------------------------------------------------------------- words */

/** Short words written in their own way when a key becomes a label. */
const ACRONYMS = new Map(
  ['CPU', 'CPUs', 'ID', 'IDs', 'IP', 'IPs', 'DNS', 'SSH', 'URL', 'ARN', 'AMI', 'IAM', 'GPU', 'GPUs', 'VPC', 'VM', 'OS', 'API', 'EBS', 'IOPS', 'TLS', 'CA', 'CIDR', 'VLAN', 'MAC'].map(w => [w.toLowerCase(), w])
);

/** A parameter's key in words: "diskSize" → "Disk size", "dedicatedCPU" → "Dedicated CPU". */
export function keyWords(key: string): string {
  const s = key
    .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
    .replace(/([A-Z]+)([A-Z][a-z]{2,})/g, '$1 $2')
    .split(/[\s_.-]+/)
    .filter(Boolean)
    .map(w => ACRONYMS.get(w.toLowerCase()) ?? w.toLowerCase())
    .join(' ');
  return s ? s[0].toUpperCase() + s.slice(1) : key;
}

const isObject = (x: unknown): x is Record<string, unknown> => !!x && typeof x === 'object' && !Array.isArray(x);

/** A value in one line, for a summary. */
export function valueWords(v: unknown): string {
  if (v === undefined || v === null || v === '') return 'not set';
  if (typeof v === 'boolean') return v ? 'Yes' : 'No';
  if (Array.isArray(v)) return v.length ? v.map(x => (isObject(x) ? JSON.stringify(x) : String(x))).join(', ') : 'none';
  if (isObject(v)) {
    const e = Object.entries(v);
    return e.length ? e.map(([k, x]) => `${k}=${isObject(x) ? JSON.stringify(x) : String(x)}`).join(', ') : 'none';
  }
  return String(v);
}

/* --------------------------------------------------------------- fields */

const HINTS = new Set(['storageClass', 'network', 'runtimeClass', 'quantity', 'image', 'hostSelector', 'text', 'secretName', 'yaml']);

/** The type a schema means, also when only its other keys show it. */
export function typeOf(s: Schema): string | undefined {
  if (s.type) return s.type;
  if (s.properties || s.additionalProperties) return 'object';
  if (s.items) return 'array';
  if (s.enum?.length) {
    const t = typeof s.enum[0];
    return t === 'string' || t === 'number' || t === 'boolean' ? t : undefined;
  }
  return undefined;
}

export function widgetOf(s: Schema): Widget {
  const hint = typeof s['x-cloister-widget'] === 'string' ? (s['x-cloister-widget'] as string) : '';
  const type = typeOf(s);
  if (hint === 'yaml') return 'yaml';
  if (hint === 'hostSelector' && type !== 'string') return 'hostSelector';
  if (s['x-kubernetes-int-or-string'] === true) return 'intOrString';
  if (s.enum?.length && type !== 'array' && type !== 'object') return 'enum';
  // A hint for a text is followed only on a text: a wrong hint must not break the field.
  if (HINTS.has(hint) && type === 'string') return hint as Widget;
  switch (type) {
    case 'string':
      return 'string';
    case 'integer':
    case 'number':
      return 'number';
    case 'boolean':
      return 'boolean';
    case 'array':
      if (s.items && typeOf(s.items) === 'string') return 'stringList';
      if (s.items && typeOf(s.items) === 'object' && s.items.properties) return 'objectList';
      return 'yaml';
    case 'object':
      if (s.properties && Object.keys(s.properties).length) return 'object';
      if (isObject(s.additionalProperties) && typeOf(s.additionalProperties as Schema) === 'string') return 'map';
      return 'yaml';
    default:
      return 'yaml';
  }
}

function optionsOf(s: Schema): FormField['options'] {
  if (!s.enum?.length) return undefined;
  const titles = isObject(s['x-cloister-enum-titles']) ? (s['x-cloister-enum-titles'] as Record<string, unknown>) : {};
  return s.enum.map(v => {
    const words = titles[String(v)];
    return { value: v, label: typeof words === 'string' ? words : v === '' ? 'Default' : String(v) };
  });
}

const text = (s: Schema, key: string) => (typeof s[key] === 'string' ? (s[key] as string) : undefined);

function fieldOf(key: string, s: Schema, path: string[], required: boolean): FormField {
  const hinted = widgetOf(s);
  // Kubernetes' own name for it: a provider need not say twice what the field is.
  const widget = hinted === 'string' && key === 'runtimeClassName' ? 'runtimeClass' : hinted;
  return {
    path: [...path, key],
    key,
    label: s.title || keyWords(key),
    help: s.description,
    widget,
    required,
    fallback: s.default,
    options: optionsOf(s),
    placeholder: text(s, 'x-cloister-placeholder'),
    unit: text(s, 'x-cloister-unit'),
    advanced: s['x-cloister-advanced'] === true && !required,
    children: widget === 'object' ? formFields(s, [...path, key]) : undefined,
    schema: s,
  };
}

/** The fields of an object schema. Order: x-cloister-order, then required ones, then as written. */
export function formFields(schema: Schema | null | undefined, path: string[] = []): FormField[] {
  const required = new Set(schema?.required ?? []);
  const order = (s: Schema) => (typeof s['x-cloister-order'] === 'number' ? (s['x-cloister-order'] as number) : Number.MAX_SAFE_INTEGER);
  return Object.entries(schema?.properties ?? {})
    .map(([k, s], i) => ({ f: fieldOf(k, s ?? {}, path, required.has(k)), o: order(s ?? {}), i }))
    .sort((a, b) => a.o - b.o || Number(b.f.required) - Number(a.f.required) || a.i - b.i)
    .map(x => x.f);
}

/* --------------------------------------------------------------- values */

/** The value at a path; undefined when any step is missing. */
export function getAt(values: unknown, path: string[]): unknown {
  let v = values;
  for (const k of path) {
    if (!isObject(v)) return undefined;
    v = v[k];
  }
  return v;
}

/** A copy with `value` at `path`; undefined removes it, and the objects it leaves empty. */
export function setAt<T extends object>(values: T | undefined, path: string[], value: unknown): T {
  const [k, ...rest] = path;
  const out: Values = { ...(isObject(values) ? values : {}) };
  if (!rest.length) {
    if (value === undefined) delete out[k];
    else out[k] = value;
    return out as T;
  }
  const child = setAt(isObject(out[k]) ? (out[k] as Values) : {}, rest, value);
  if (Object.keys(child).length) out[k] = child;
  else delete out[k];
  return out as T;
}

/** The values with every default filled in: what the provider will use. */
export function withDefaults(schema: Schema | null | undefined, value: unknown): unknown {
  if (!schema) return value;
  if (value === undefined) {
    if (schema.default !== undefined) return withDefaults({ ...schema, default: undefined }, schema.default);
    if (typeOf(schema) === 'object' && schema.properties) {
      const o = withDefaults(schema, {}) as Values;
      return Object.keys(o).length ? o : undefined;
    }
    return undefined;
  }
  if (isObject(value) && schema.properties) {
    const out: Values = { ...value };
    for (const [k, s] of Object.entries(schema.properties)) {
      const v = withDefaults(s, value[k]);
      if (v !== undefined) out[k] = v;
    }
    return out;
  }
  if (Array.isArray(value) && schema.items) return value.map(x => withDefaults(schema.items, x));
  return value;
}

export interface SummaryRow {
  label: string;
  words: string;
  isDefault: boolean;
  path: string;
}

/** A pool's parameters in words, defaults included: for a summary and the pool's page. */
export function summaryRows(schema: Schema | null | undefined, values: Values | undefined): SummaryRow[] {
  const rows: SummaryRow[] = [];
  const known = new Set<string>();
  const walk = (fields: FormField[], prefix: string) => {
    for (const f of fields) {
      known.add(f.path.join('.'));
      if (f.children) {
        walk(f.children, `${prefix}${f.label}: `);
        continue;
      }
      const set = getAt(values, f.path);
      const v = set ?? f.fallback;
      if (v === undefined || v === '') continue;
      const option = f.options?.find(o => o.value === v);
      rows.push({ label: `${prefix}${f.label}`, words: `${option?.label ?? valueWords(v)}${f.unit ? ` ${f.unit}` : ''}`, isDefault: set === undefined, path: f.path.join('.') });
    }
  };
  walk(formFields(schema), '');
  // A parameter the schema does not name is still shown: hiding it would hide what the pool runs with.
  for (const [k, v] of Object.entries(values ?? {})) if (!known.has(k)) rows.push({ label: k, words: valueWords(v), isDefault: false, path: k });
  return rows;
}

/* ----------------------------------------------------------- validation */

const patterns = new Map<string, RegExp | null>();

/** A schema's pattern as a RegExp; null when this browser cannot read it (the API server still checks it). */
export function compilePattern(p: string): RegExp | null {
  const hit = patterns.get(p);
  if (hit !== undefined) return hit;
  let re: RegExp | null = null;
  try {
    re = new RegExp(p);
  } catch {
    re = null;
  }
  patterns.set(p, re);
  return re;
}

const at = (path: string, key: string) => (path ? `${path}.${key}` : key);
const QUANTITY = /^\+?(\d+(\.\d*)?|\.\d+)(m|k|M|G|T|P|E|Ki|Mi|Gi|Ti|Pi|Ei|[eE][+-]?\d+)?$/;

/** Why a text is not a Kubernetes quantity, or null. */
export function quantityProblem(q: string): string | null {
  return QUANTITY.test(q) ? null : 'Write an amount as 4Gi, 500Mi or 2.';
}

function numberProblem(s: Schema, v: number): string | null {
  if (typeOf(s) === 'integer' && !Number.isInteger(v)) return 'A whole number.';
  const lo = typeof s.exclusiveMinimum === 'number' ? s.exclusiveMinimum : s.minimum;
  const loOpen = !!s.exclusiveMinimum || s.exclusiveMinimum === 0;
  const hi = typeof s.exclusiveMaximum === 'number' ? s.exclusiveMaximum : s.maximum;
  const hiOpen = !!s.exclusiveMaximum || s.exclusiveMaximum === 0;
  if (lo !== undefined && (loOpen ? v <= lo : v < lo)) return loOpen ? `More than ${lo}.` : `At least ${lo}.`;
  if (hi !== undefined && (hiOpen ? v >= hi : v > hi)) return hiOpen ? `Less than ${hi}.` : `At most ${hi}.`;
  if (s.multipleOf && Math.abs(v / s.multipleOf - Math.round(v / s.multipleOf)) > 1e-9) return `A multiple of ${s.multipleOf}.`;
  return null;
}

function stringProblem(s: Schema, v: string, required: boolean): string | null {
  if (required && v === '') return 'Fill this in.';
  // An empty optional text means "the default": patterns and quantities do not apply to it.
  if (v === '' && !s.minLength) return null;
  if (s.minLength !== undefined && v.length < s.minLength) return `At least ${s.minLength} characters.`;
  if (s.maxLength !== undefined && v.length > s.maxLength) return `At most ${s.maxLength} characters.`;
  if (s.pattern) {
    const re = compilePattern(s.pattern);
    if (re && !re.test(v)) return `It must match ${s.pattern}.`;
  }
  return s['x-cloister-widget'] === 'quantity' ? quantityProblem(v) : null;
}

/** Every problem of a value against its schema, each with its path. */
export function validate(schema: Schema | null | undefined, value: unknown, path = '', required = false): SchemaProblem[] {
  if (!schema) return [];
  const one = (t: string | null): SchemaProblem[] => (t ? [{ path, text: t }] : []);
  if (value === undefined) return one(required && schema.default === undefined ? 'Fill this in.' : null);
  if (value === null) return one(schema.nullable ? null : 'Empty is not a value here: fill it in or remove it.');
  if (schema['x-kubernetes-int-or-string'] === true) {
    if (typeof value === 'string') return one(stringProblem(schema, value, required));
    return one(typeof value === 'number' ? numberProblem(schema, value) : 'A number or a text.');
  }
  const notListed = !!schema.enum?.length && !schema.enum.some(e => e === value) && (value !== '' || required) ? `One of ${schema.enum.map(String).join(', ')}.` : null;
  switch (typeOf(schema)) {
    case 'string':
      return one(typeof value !== 'string' ? 'A text.' : notListed ?? stringProblem(schema, value, required));
    case 'integer':
    case 'number':
      return one(typeof value !== 'number' || !isFinite(value) ? 'A number.' : notListed ?? numberProblem(schema, value));
    case 'boolean':
      return one(typeof value === 'boolean' ? null : 'Yes or no.');
    case 'array': {
      if (!Array.isArray(value)) return one('A list.');
      const out: SchemaProblem[] = [];
      if (schema.minItems !== undefined && value.length < schema.minItems) out.push({ path, text: `At least ${schema.minItems}.` });
      if (schema.maxItems !== undefined && value.length > schema.maxItems) out.push({ path, text: `At most ${schema.maxItems}.` });
      value.forEach((x, i) => out.push(...validate(schema.items, x, `${path}[${i}]`, true)));
      return out;
    }
    case 'object':
      return isObject(value) ? objectProblems(schema, value, path) : one('A group of settings.');
    default:
      return [];
  }
}

function objectProblems(schema: Schema, value: Values, path: string): SchemaProblem[] {
  const out: SchemaProblem[] = [];
  const props = schema.properties ?? {};
  const required = schema.required ?? [];
  for (const k of required) if (!(k in props) && value[k] === undefined) out.push({ path: at(path, k), text: 'Fill this in.' });
  for (const [k, s] of Object.entries(props)) out.push(...validate(s, value[k], at(path, k), required.includes(k)));
  const extra = Object.keys(value).filter(k => !(k in props));
  const closed = schema.additionalProperties === false || Object.keys(props).length > 0;
  if (isObject(schema.additionalProperties)) for (const k of extra) out.push(...validate(schema.additionalProperties as Schema, value[k], at(path, k)));
  else if (closed && schema.additionalProperties !== true && schema['x-kubernetes-preserve-unknown-fields'] !== true)
    for (const k of extra) out.push({ path: at(path, k), text: `There is no setting named ${k}.` });
  const n = Object.keys(value).length;
  if (schema.minProperties !== undefined && n < schema.minProperties) out.push({ path, text: `At least ${schema.minProperties}.` });
  if (schema.maxProperties !== undefined && n > schema.maxProperties) out.push({ path, text: `At most ${schema.maxProperties}.` });
  return out;
}

/** The problem of a field, or the first one inside it. */
export function problemAt(problems: SchemaProblem[], path: string[]): string | null {
  const p = path.join('.');
  return (problems.find(x => x.path === p) ?? problems.find(x => x.path.startsWith(`${p}.`) || x.path.startsWith(`${p}[`)))?.text ?? null;
}

/* ------------------------------------------------ checking a schema itself */

const TYPES = new Set(['string', 'integer', 'number', 'boolean', 'array', 'object']);

/** What is wrong with a provider's schema, for the person who writes it. */
export function schemaProblems(schema: unknown, path = ''): SchemaProblem[] {
  if (schema === undefined || schema === null) return [];
  if (!isObject(schema)) return [{ path, text: 'A schema is an object.' }];
  const s = schema as Schema;
  const out: SchemaProblem[] = [];
  const say = (t: string, p = path) => out.push({ path: p, text: t });
  const type = typeOf(s);
  if (!path && type !== 'object') return [{ path, text: 'The schema of the parameters must be of type object, with properties.' }];
  if (s.type !== undefined && !TYPES.has(s.type)) say(`${String(s.type)} is not a type: use string, integer, number, boolean, array or object.`);
  if (type === undefined && s['x-kubernetes-int-or-string'] !== true && s['x-kubernetes-preserve-unknown-fields'] !== true) say('It has no type: people will have to write it as YAML.');
  if (s.pattern !== undefined && (typeof s.pattern !== 'string' || !compilePattern(s.pattern))) say(`The pattern ${String(s.pattern)} is not a regular expression this console can read.`);
  const hint = s['x-cloister-widget'];
  if (hint !== undefined && !HINTS.has(String(hint))) say(`x-cloister-widget ${String(hint)} is unknown: use ${[...HINTS].join(', ')}.`);
  const required = Array.isArray(s.required) ? s.required : [];
  if (s.required !== undefined && !Array.isArray(s.required)) say('required is a list of names.');
  if (s.default !== undefined) for (const p of validate({ ...s, default: undefined }, s.default, path)) say(`The default does not pass its own rules: ${p.text}`, p.path);
  if (isObject(s.properties)) {
    for (const k of required) if (!(k in s.properties)) say('It is required, but it is not among the properties.', at(path, k));
    for (const [k, v] of Object.entries(s.properties)) out.push(...schemaProblems(v ?? {}, at(path, k)));
  }
  if (type === 'array' && !s.items) say('A list needs items: what each entry is.');
  else if (s.items) out.push(...schemaProblems(s.items, `${path}[]`));
  if (isObject(s.additionalProperties)) out.push(...schemaProblems(s.additionalProperties, at(path, '*')));
  return out;
}

/** A quantity as a number (bytes, or cores); null when it is not one. */
export const quantity = (q: unknown): number | null => (typeof q === 'number' || typeof q === 'string' ? parseQuantity(q) : null);
