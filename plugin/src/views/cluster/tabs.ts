/* The tabs of a hosted cluster's page: the third part of its URL. "upgrade" and "edit" are pages under it. */

export const TABS = [
  { id: 'summary', label: 'Summary' },
  { id: 'nodes', label: 'Nodes' },
  { id: 'workloads', label: 'Workloads' },
  { id: 'control-plane', label: 'Control plane' },
  { id: 'backups', label: 'Backups' },
  { id: 'networking', label: 'Networking' },
  { id: 'access', label: 'Access' },
  { id: 'events', label: 'Events' },
  { id: 'yaml', label: 'YAML' },
] as const;

export type TabId = (typeof TABS)[number]['id'];
export type Part = TabId | 'upgrade' | 'edit';

export const partOf = (s: string | undefined): Part => (s === 'upgrade' || s === 'edit' || TABS.some(t => t.id === s) ? (s as Part) : 'summary');
