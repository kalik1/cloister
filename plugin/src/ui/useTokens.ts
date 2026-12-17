import { useTheme } from '@mui/material/styles';
import { CloisterTokens, cloisterTokens } from './tokens';

/** Cloister tokens for the current Headlamp theme (light or dark). */
export function useTokens(): CloisterTokens {
  return cloisterTokens(useTheme());
}
