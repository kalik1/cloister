/*
 * Node pools: the list, /cloister/pools/new?cluster=&provider=, and
 * /cloister/pools/<cluster>/<pool>[/machines|settings|edit|yaml].
 */

import React from 'react';
import { ViewProps } from '../../shell/nav';
import { NewPool } from './PoolEditor';
import { PoolList } from './PoolList';
import { PoolPage } from './PoolPage';

export default function PoolsView({ a, b, c }: ViewProps) {
  if (a === 'new' && !b) return <NewPool />;
  if (a && b) return <PoolPage clusterName={a} name={b} tab={c} />;
  return <PoolList />;
}
