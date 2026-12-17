/*
 * CloisterConfig: the installation's settings as a form edits them, what
 * is wrong with them, and what a change does.
 */

import { cidrProblem, isIP } from './clusterSpecCidr';
import { FieldProblem, sshKeyProblem } from './poolSpec';
import { API_VERSION, CloisterConfig, CloisterConfigSpec, CONFIG_NAME } from './types';

/** The config to edit: the one that exists, or an empty one to create. */
export const configToEdit = (c: CloisterConfig | null): CloisterConfig => c ?? { apiVersion: API_VERSION, kind: 'CloisterConfig', metadata: { name: CONFIG_NAME }, spec: {} };

export function configProblems(s: CloisterConfigSpec | undefined): FieldProblem[] {
  const out: FieldProblem[] = [];
  const say = (field: string, text: string | null) => text && out.push({ field, text });
  const d = s?.defaults;
  if (d?.kubernetesVersion && !/^v1\.\d+\.\d+$/.test(d.kubernetesVersion)) say('defaults.kubernetesVersion', 'Write it as v1.34.2.');
  for (const k of d?.sshAuthorizedKeys ?? []) say('defaults.sshAuthorizedKeys', sshKeyProblem(k));
  for (const x of s?.managementCIDRs ?? []) say('managementCIDRs', cidrProblem(x) && `${x}: ${cidrProblem(x)}`);
  if (s?.nodeAddress && !isIP(s.nodeAddress) && !/^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/.test(s.nodeAddress)) say('nodeAddress', 'An IP address or a name.');
  if (s?.ingressDomain && !/^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)+$/.test(s.ingressDomain)) say('ingressDomain', 'A domain without https:// and without a star, as apps.example.org.');
  const m = s?.metal;
  if (m?.externalURL && !/^https:\/\/[^\s/]+(:\d+)?$/.test(m.externalURL)) say('metal.externalURL', 'An address as https://192.0.2.1:30443, without a path.');
  if (m?.mediaLifetimeHours !== undefined && !(Number.isInteger(m.mediaLifetimeHours) && m.mediaLifetimeHours >= 1)) say('metal.mediaLifetimeHours', 'One hour or more.');
  return out;
}

/** What a change of the settings does, one line each. */
export function configEffects(before: CloisterConfigSpec | undefined, after: CloisterConfigSpec | undefined, joined: number): string[] {
  const out: string[] = [];
  const same = (a: unknown, b: unknown) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
  if (!same(before?.defaults, after?.defaults)) out.push('New clusters start with the new defaults. The clusters that exist do not change.');
  if (!same(before?.managementCIDRs, after?.managementCIDRs)) out.push('The network rules of every hosted cluster are written again: nodes that run here are kept from these networks.');
  if (before?.nodeAddress !== after?.nodeAddress) out.push('New clusters on a node port use the new address. The clusters that exist keep theirs.');
  if (before?.ingressDomain !== after?.ingressDomain) out.push('New clusters published by name get one under this domain. The clusters that exist keep theirs.');
  const on = !!after?.metal?.enabled;
  if (!!before?.metal?.enabled !== on)
    out.push(
      on
        ? 'The boot server starts, with a volume for Fedora CoreOS images (about 1 GB each). Machines can then join from a USB stick or the network.'
        : `The boot server stops: boot media can no longer be downloaded or used.${joined ? ' The machines that joined keep working, but cannot be wiped or come back.' : ''}`
    );
  else if (on && !same(before?.metal, after?.metal)) out.push('The boot server restarts with the new settings. Boot media made for another address must be downloaded again.');
  return out;
}
