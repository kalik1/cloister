/*
 * Physical machines: /cloister/hosts, /hosts/host/<name>[/machine|edit|yaml], /hosts/media, /hosts/media/new,
 * /hosts/media/item/<name>.
 */

import React from 'react';
import { ViewProps } from '../../shell/nav';
import { HostList } from './HostList';
import { HostPage } from './HostPage';
import { MediaList } from './MediaList';
import { MediaPage } from './MediaPage';
import { NewMedia } from './NewMedia';

export default function HostsView({ a, b, c }: ViewProps) {
  if (a === 'host' && b) return <HostPage name={b} tab={c} />;
  if (a === 'media') return b === 'new' ? <NewMedia /> : b === 'item' && c ? <MediaPage name={c} /> : <MediaList />;
  return <HostList />;
}
