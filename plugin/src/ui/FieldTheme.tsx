/*
 * Headlamp draws its fields as a line under the text. Cloister is mostly
 * forms and filters, where a box shows better what can be typed in and
 * keeps labels and buttons on one line, so every field here is outlined.
 */

import { Theme, ThemeProvider } from '@mui/material/styles';
import React from 'react';

const outlined = (t: Theme): Theme => {
  const variant = { defaultProps: { variant: 'outlined' as const } };
  return { ...t, components: { ...t.components, MuiTextField: { ...t.components?.MuiTextField, ...variant }, MuiFormControl: { ...t.components?.MuiFormControl, ...variant } } };
};

export function FieldTheme({ children }: { children: React.ReactNode }) {
  return <ThemeProvider theme={outlined}>{children}</ThemeProvider>;
}
