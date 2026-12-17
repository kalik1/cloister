/* Node providers: the catalogue, /cloister/providers/new[?edit=<name>] and /cloister/providers/provider/<name>. */

import React from 'react';
import { ViewProps } from '../../shell/nav';
import { AddProvider } from './AddProvider';
import { Catalogue } from './Catalogue';
import { ProviderPage } from './ProviderPage';

export default function ProvidersView({ a, b }: ViewProps) {
  if (a === 'new') return <AddProvider />;
  if (a === 'provider' && b) return <ProviderPage name={b} />;
  return <Catalogue />;
}
