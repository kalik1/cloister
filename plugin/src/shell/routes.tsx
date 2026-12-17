/*
 * The view table: every screen of Cloister and its tab in the top bar.
 * CloisterApp renders the current one. A view is src/views/<area>/index.tsx
 * (default export, ViewProps).
 */

import React from 'react';
import ActivityView from '../views/activity';
import ClustersView from '../views/clusters';
import CreateView from '../views/create';
import HostsView from '../views/hosts';
import OverviewView from '../views/overview';
import PoolsView from '../views/pools';
import ProvidersView from '../views/providers';
import SettingsView from '../views/settings';
import { View, ViewProps } from './nav';

export interface ViewDef {
  view: View;
  label: string;
  component: React.ComponentType<ViewProps>;
  /** Shown under another tab: the create flow belongs to the clusters. */
  under?: View;
}

export const VIEW_TABLE: ViewDef[] = [
  { view: 'overview', label: 'Overview', component: OverviewView },
  { view: 'clusters', label: 'Clusters', component: ClustersView },
  { view: 'create', label: 'New cluster', component: CreateView, under: 'clusters' },
  { view: 'pools', label: 'Node pools', component: PoolsView },
  { view: 'hosts', label: 'Hosts', component: HostsView },
  { view: 'providers', label: 'Providers', component: ProvidersView },
  { view: 'activity', label: 'Activity', component: ActivityView },
  { view: 'settings', label: 'Settings', component: SettingsView },
];

export const TABS = VIEW_TABLE.filter(d => !d.under);

/** The tab that is lit for a view. */
export const tabOf = (view: View): View => VIEW_TABLE.find(d => d.view === view)?.under ?? view;
