/* A new hosted cluster (/cloister/create) and its creation, step by step (/cloister/create/<name>). */

import React from 'react';
import { ViewProps } from '../../shell/nav';
import { ProgressPage } from './Progress';
import { Wizard } from './Wizard';

export default function CreateView({ a }: ViewProps) {
  return a ? <ProgressPage name={a} /> : <Wizard />;
}
