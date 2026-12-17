/*
 * Cloister's design tokens (DESIGN.md "Tokens").
 *
 * The idea: a cloister seen from above. One walled court per hosted
 * cluster, its nodes as cells around it, the wall drawn by what separates
 * it from this cluster. The plan sits on the roof band, always dark, the
 * brown of roof tiles at dusk, and is the one loud element of a screen.
 * Everything else is Headlamp's theme and font, quiet and dense: hairline
 * panels, tabular numbers.
 *
 * State colours are the family's (Hangar, Cairn, Cellar), always with a
 * word: green (ready), ochre (needs a look), garnet (failed), cobalt
 * (something runs; pulses unless reduced motion), slate (off, waiting).
 */

import { Theme } from '@mui/material/styles';
import { Tone } from '../model/phase';

export const STATE: Record<Tone, string> = {
  ok: '#3BA57E',
  warn: '#D9A02B',
  err: '#D3424F',
  move: '#4A86E0',
  idle: '#7C8A94',
};

export type StateTone = Tone;

export interface CloisterTokens {
  dark: boolean;
  /** The roof band (always dark): the one loud element of a screen. */
  band: string;
  bandEdge: string;
  bandText: string;
  bandMuted: string;
  /** The plan on the band: the wall's stone, and the ground of the court. */
  wall: string;
  court: string;
  /** Page background, panel surface, hairlines. */
  sunken: string;
  surface: string;
  rule: string;
  text: string;
  muted: string;
  selected: string;
  hover: string;
  /** Headlamp's primary: buttons, links, focus. */
  accent: string;
  focus: string;
  meterTrack: string;
  meterFill: string;
  /** Tinted backgrounds for notices and chips. */
  tint: Record<Tone, string>;
  radius: { chip: number; panel: number };
  font: { mono: string };
  /** The type scale (rem). */
  /** verdict is responsive (sx only): smaller on a phone, where six lines of it would push the band's content off the screen. */
  type: { verdict: { xs: string; sm: string }; title: string; section: string; body: string; small: string };
}

const alpha = (hex: string, a: number) =>
  `${hex}${Math.round(a * 255)
    .toString(16)
    .padStart(2, '0')}`;

export function cloisterTokens(theme: Theme): CloisterTokens {
  const dark = theme.palette.mode === 'dark';
  return {
    dark,
    band: dark ? '#2A2320' : '#2E2723',
    bandEdge: '#4C403A',
    bandText: '#F1EBE5',
    bandMuted: '#B5A79B',
    wall: '#D8C9B8',
    court: '#3A312C',
    sunken: dark ? '#171513' : '#F5F3F1',
    surface: theme.palette.background.paper,
    rule: theme.palette.divider,
    text: theme.palette.text.primary,
    muted: theme.palette.text.secondary,
    selected: dark ? 'rgba(74,134,224,0.18)' : 'rgba(74,134,224,0.12)',
    hover: dark ? 'rgba(255,255,255,0.04)' : 'rgba(16,24,32,0.04)',
    accent: theme.palette.primary.main,
    focus: dark ? '#8AB4F8' : '#2F68C0',
    meterTrack: dark ? 'rgba(255,255,255,0.08)' : 'rgba(16,24,32,0.08)',
    meterFill: dark ? '#5B97EA' : '#3570C8',
    tint: {
      ok: alpha(STATE.ok, dark ? 0.14 : 0.1),
      warn: alpha(STATE.warn, dark ? 0.16 : 0.13),
      err: alpha(STATE.err, dark ? 0.16 : 0.1),
      move: alpha(STATE.move, dark ? 0.16 : 0.1),
      idle: alpha(STATE.idle, dark ? 0.16 : 0.1),
    },
    radius: { chip: 2, panel: 4 },
    font: {
      mono: 'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, "Liberation Mono", monospace',
    },
    type: { verdict: { xs: '1.125rem', sm: '1.375rem' }, title: '1.25rem', section: '1rem', body: '0.875rem', small: '0.75rem' },
  };
}

/** Numbers line up in tables, axes and readouts. */
export const tabular = { fontVariantNumeric: 'tabular-nums' } as const;

/** Text colour for a state word (garnet and ochre darken a bit on light backgrounds). */
export function stateText(tone: Tone, dark: boolean): string {
  if (dark) return STATE[tone];
  return { ok: '#23805E', warn: '#8F630C', err: '#B8303C', move: '#2F68C0', idle: '#56646D' }[tone];
}

/** An outlined button on the band: light text in both themes, readable when disabled. */
export function bandButton(t: CloisterTokens) {
  return {
    color: t.bandText,
    borderColor: `${t.bandText}59`,
    '&:hover': { borderColor: t.bandText, background: 'rgba(255,255,255,0.06)' },
    '&.Mui-disabled': { color: `${t.bandText}66`, borderColor: `${t.bandText}26` },
    '&:focus-visible': { outline: `2px solid ${t.bandText}`, outlineOffset: 2 },
  };
}

/** The band's one filled button (New cluster, Get a kubeconfig): light on the band, readable when disabled. */
export function bandPrimaryButton(t: CloisterTokens) {
  return {
    background: t.bandText,
    color: t.band,
    '&:hover': { background: '#FFFFFF' },
    '&.Mui-disabled': { background: `${t.bandText}33`, color: `${t.bandText}99` },
    '&:focus-visible': { outline: `2px solid ${t.bandText}`, outlineOffset: 2 },
  };
}

/** The visible keyboard focus every interactive element gets. */
export function focusRing(t: CloisterTokens, offset = 2) {
  return { '&:focus-visible': { outline: `2px solid ${t.focus}`, outlineOffset: offset } };
}
