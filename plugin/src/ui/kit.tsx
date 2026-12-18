/*
 * Cloister's small UI kit (from Cairn's): pages, panels, key/value rows,
 * progress bars, notices, buttons, toolbars, empty states, identifiers.
 * Quiet by design; the roof band (<Band/>) is the one loud element of a
 * screen.
 */

import { Icon } from '@iconify/react';
import Box, { BoxProps } from '@mui/material/Box';
import Button, { ButtonProps } from '@mui/material/Button';
import IconButton from '@mui/material/IconButton';
import Link from '@mui/material/Link';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';
import React from 'react';
import { Link as RouterLink } from 'react-router-dom';
import { Tone } from '../model/phase';
import { focusRing, STATE, stateText, tabular } from './tokens';
import { useTokens } from './useTokens';

/* ----------------------------------------------------------------- page */

/** A view's content area: title row, optional actions, then the body. */
export function Page({
  title,
  subtitle,
  actions,
  children,
  maxWidth = 1600,
}: {
  title?: React.ReactNode;
  subtitle?: React.ReactNode;
  actions?: React.ReactNode;
  children: React.ReactNode;
  maxWidth?: number;
}) {
  const t = useTokens();
  return (
    <Box sx={{ px: { xs: 1.5, sm: 2, md: 3 }, py: 2.5, maxWidth, mx: 'auto', display: 'flex', flexDirection: 'column', gap: 2 }}>
      {(title || actions) && (
        <Box sx={{ display: 'flex', alignItems: 'flex-end', gap: 2, flexWrap: 'wrap' }}>
          {/* The text takes the row; on a narrow screen the actions go under it instead of squeezing it. */}
          <Box sx={{ flex: '1 1 320px', minWidth: 0 }}>
            {title && (
              <Typography component="h1" sx={{ fontSize: t.type.title, fontWeight: 600, lineHeight: 1.3, overflowWrap: 'anywhere' }}>
                {title}
              </Typography>
            )}
            {subtitle && <Typography sx={{ color: t.muted, fontSize: t.type.body, mt: 0.25, maxWidth: '75ch', textWrap: 'pretty' }}>{subtitle}</Typography>}
          </Box>
          {actions && <Box sx={{ display: 'flex', gap: 1, flexWrap: 'wrap', alignItems: 'center' }}>{actions}</Box>}
        </Box>
      )}
      {children}
    </Box>
  );
}

/** Responsive columns of panels (not a grid of identical cards: panels differ). */
export function Columns({ min = 320, gap = 2, children, sx }: { min?: number; gap?: number; children: React.ReactNode; sx?: BoxProps['sx'] }) {
  return <Box sx={{ display: 'grid', gridTemplateColumns: `repeat(auto-fit, minmax(min(${min}px, 100%), 1fr))`, gap, alignItems: 'start', ...sx }}>{children}</Box>;
}

/** Panels under each other: one column of <Columns/>, when panels of different heights would leave holes in its rows. */
export function Stack({ children }: { children: React.ReactNode }) {
  return <Box sx={{ display: 'flex', flexDirection: 'column', gap: 2, minWidth: 0 }}>{children}</Box>;
}

/* ---------------------------------------------------------------- panel */

export function Panel({
  title,
  icon,
  actions,
  children,
  dense,
  sx,
  footer,
  id,
}: {
  title?: React.ReactNode;
  icon?: string;
  actions?: React.ReactNode;
  children?: React.ReactNode;
  dense?: boolean;
  sx?: BoxProps['sx'];
  footer?: React.ReactNode;
  id?: string;
}) {
  const t = useTokens();
  return (
    <Box
      component="section"
      id={id}
      sx={{ border: `1px solid ${t.rule}`, borderRadius: `${t.radius.panel}px`, background: t.surface, minWidth: 0, display: 'flex', flexDirection: 'column', ...sx }}
    >
      {(title || actions) && (
        <Box sx={{ display: 'flex', alignItems: 'center', gap: 1, px: 2, minHeight: 44, borderBottom: `1px solid ${t.rule}`, flexWrap: 'wrap' }}>
          {icon && <Icon icon={icon} width={18} style={{ color: t.muted, flex: 'none' }} />}
          <Typography component="h2" sx={{ fontSize: t.type.section, fontWeight: 600, flex: 1, minWidth: 0 }} noWrap>
            {title}
          </Typography>
          {actions}
        </Box>
      )}
      <Box sx={{ p: dense ? 0 : 2, flex: 1, minWidth: 0 }}>{children}</Box>
      {footer && <Box sx={{ px: 2, py: 1, borderTop: `1px solid ${t.rule}` }}>{footer}</Box>}
    </Box>
  );
}

/** The roof band: the one loud element of a screen. Always dark. */
export function Band({ children, sx, label }: { children: React.ReactNode; sx?: BoxProps['sx']; label?: string }) {
  const t = useTokens();
  return (
    <Box
      component="section"
      aria-label={label}
      sx={{
        background: t.band,
        color: t.bandText,
        border: `1px solid ${t.bandEdge}`,
        borderRadius: `${t.radius.panel}px`,
        p: { xs: 1.75, md: 2.5 },
        position: 'relative',
        minWidth: 0,
        ...sx,
      }}
    >
      {children}
    </Box>
  );
}

/* ------------------------------------------------------- key/value rows */

export function KV({ rows, labelWidth = 170, onBand }: { rows: ([React.ReactNode, React.ReactNode] | null | false)[]; labelWidth?: number; onBand?: boolean }) {
  const t = useTokens();
  return (
    <Box
      component="dl"
      sx={{ m: 0, display: 'grid', gridTemplateColumns: `minmax(100px, ${labelWidth}px) minmax(0, 1fr)`, columnGap: 2, rowGap: 0.75, fontSize: t.type.body }}
    >
      {rows
        .filter((r): r is [React.ReactNode, React.ReactNode] => !!r)
        .map(([k, v], i) => (
          <React.Fragment key={i}>
            <Box component="dt" sx={{ color: onBand ? t.bandMuted : t.muted, m: 0 }}>
              {k}
            </Box>
            <Box component="dd" sx={{ m: 0, minWidth: 0, overflowWrap: 'anywhere', ...tabular }}>
              {v ?? '—'}
            </Box>
          </React.Fragment>
        ))}
    </Box>
  );
}

/* ------------------------------------------------------------- progress */

/** A thin progress bar with a label; `pct` null draws an indeterminate dash. */
export function Progress({ pct, label, width = '100%', tone = 'move' }: { pct: number | null | undefined; label?: string; width?: number | string; tone?: Tone }) {
  const t = useTokens();
  const v = pct === null || pct === undefined ? null : Math.max(0, Math.min(100, pct));
  return (
    <Box
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={v === null ? undefined : Math.round(v)}
      sx={{ width, height: 6, borderRadius: 1, background: t.meterTrack, overflow: 'hidden', display: 'inline-block', verticalAlign: 'middle' }}
    >
      <Box sx={{ height: '100%', width: v === null ? '30%' : `${v}%`, background: STATE[tone], opacity: v === null ? 0.5 : 1 }} />
    </Box>
  );
}

/* --------------------------------------------------------------- notice */

const NOTICE_ICON: Record<Tone, string> = {
  ok: 'mdi:check-circle-outline',
  warn: 'mdi:alert-outline',
  err: 'mdi:alert-octagon-outline',
  move: 'mdi:progress-clock',
  idle: 'mdi:information-outline',
};

/** An inline notice: what is going on, and what to do about it. */
export function Notice({
  tone = 'idle',
  title,
  children,
  action,
  icon,
  sx,
}: {
  tone?: Tone;
  title?: React.ReactNode;
  children?: React.ReactNode;
  action?: React.ReactNode;
  icon?: string;
  sx?: BoxProps['sx'];
}) {
  const t = useTokens();
  return (
    <Box
      role={tone === 'err' ? 'alert' : 'status'}
      sx={{
        display: 'flex',
        gap: 1.25,
        alignItems: 'flex-start',
        flexWrap: 'wrap',
        px: 1.75,
        py: 1.25,
        borderRadius: `${t.radius.panel}px`,
        background: t.tint[tone],
        borderLeft: `3px solid ${STATE[tone]}`,
        fontSize: t.type.body,
        lineHeight: 1.5,
        ...sx,
      }}
    >
      <Icon icon={icon ?? NOTICE_ICON[tone]} width={18} style={{ color: stateText(tone, t.dark), flex: 'none', marginTop: 1 }} />
      {/* Wide enough to read: on a narrow screen the action goes below the words instead of squeezing them. */}
      <Box sx={{ flex: '1 1 280px', minWidth: 0 }}>
        {title && <Box sx={{ fontWeight: 600 }}>{title}</Box>}
        {children && <Box sx={{ color: t.text, maxWidth: '75ch', '& p': { m: 0, mb: 0.5 } }}>{children}</Box>}
      </Box>
      {action && <Box sx={{ flex: 'none', alignSelf: 'center' }}>{action}</Box>}
    </Box>
  );
}

/* -------------------------------------------------------------- buttons */

/** A button with an optional reason when disabled (shown as its tooltip). */
export function Action({ icon, children, reason, disabled, ...rest }: ButtonProps & { icon?: string; reason?: string | null }) {
  const t = useTokens();
  const off = disabled || !!reason;
  const btn = (
    <Button
      size="small"
      variant="outlined"
      startIcon={icon ? <Icon icon={icon} width={17} /> : undefined}
      disabled={off}
      {...rest}
      sx={{ textTransform: 'none', fontWeight: 600, whiteSpace: 'nowrap', ...(rest.sx as object) }}
    >
      {children}
    </Button>
  );
  // A disabled button takes no focus: the span does, so a keyboard user reads the reason too.
  return reason ? (
    <Tooltip title={reason}>
      <Box component="span" tabIndex={0} sx={{ display: 'inline-flex', borderRadius: '4px', ...focusRing(t) }}>
        {btn}
      </Box>
    </Tooltip>
  ) : (
    btn
  );
}

/** A button that is a link inside Headlamp (router navigation, opens in a new tab with a modifier). */
export function LinkAction({ to, icon, children, variant = 'outlined', reason, ...rest }: ButtonProps & { to: string; icon?: string; reason?: string | null }) {
  if (reason)
    return (
      <Action icon={icon} reason={reason} variant={variant} {...rest}>
        {children}
      </Action>
    );
  return (
    <Button
      component={RouterLink as any}
      to={to}
      size="small"
      variant={variant}
      startIcon={icon ? <Icon icon={icon} width={17} /> : undefined}
      {...(rest as any)}
      sx={{ textTransform: 'none', fontWeight: 600, whiteSpace: 'nowrap', ...(rest.sx as object) }}
    >
      {children}
    </Button>
  );
}

export function IconAction({
  icon,
  label,
  onClick,
  disabled,
  size = 18,
  color,
}: {
  icon: string;
  label: string;
  onClick?: (e: React.MouseEvent) => void;
  disabled?: boolean;
  size?: number;
  color?: string;
}) {
  return (
    <Tooltip title={label}>
      <span>
        <IconButton size="small" aria-label={label} onClick={onClick} disabled={disabled} sx={{ color }}>
          <Icon icon={icon} width={size} />
        </IconButton>
      </span>
    </Tooltip>
  );
}

/** A plain text link inside Headlamp. */
export function RLink({ to, children, title, muted }: { to: string; children: React.ReactNode; title?: string; muted?: boolean }) {
  const t = useTokens();
  return (
    <Link component={RouterLink} to={to} title={title} underline="hover" sx={{ color: muted ? t.muted : undefined, fontWeight: 500 }}>
      {children}
    </Link>
  );
}

export function Toolbar({ children, sx }: { children: React.ReactNode; sx?: BoxProps['sx'] }) {
  const t = useTokens();
  return (
    <Box role="toolbar" sx={{ display: 'flex', alignItems: 'center', flexWrap: 'wrap', gap: 1, px: 1.5, py: 1, borderBottom: `1px solid ${t.rule}`, ...sx }}>
      {children}
    </Box>
  );
}

/* ---------------------------------------------------------- empty state */

export function Empty({ icon, title, children, action }: { icon: string; title: string; children?: React.ReactNode; action?: React.ReactNode }) {
  const t = useTokens();
  return (
    <Box sx={{ py: 5, px: 3, display: 'flex', flexDirection: 'column', alignItems: 'center', textAlign: 'center', gap: 1 }}>
      <Icon icon={icon} width={34} style={{ color: t.muted, opacity: 0.8 }} />
      <Typography sx={{ fontWeight: 600, fontSize: t.type.section }}>{title}</Typography>
      {children && (
        <Typography component="div" sx={{ color: t.muted, fontSize: t.type.body, maxWidth: '65ch' }}>
          {children}
        </Typography>
      )}
      {action && <Box sx={{ mt: 1, display: 'flex', gap: 1, flexWrap: 'wrap', justifyContent: 'center' }}>{action}</Box>}
    </Box>
  );
}

/* -------------------------------------------------------- identifiers */

/** A Kubernetes identifier (a cluster, pool, namespace or pod name). */
/** An address that breaks, when it must, before its port and not inside a number. */
export function Address({ url }: { url: string }) {
  const at = url.search(/:\d+$/);
  return (
    <Mono>
      {at > 0 ? url.slice(0, at) : url}
      {at > 0 && <wbr />}
      {at > 0 && url.slice(at)}
    </Mono>
  );
}

export function Mono({ children, muted, title }: { children: React.ReactNode; muted?: boolean; title?: string }) {
  const t = useTokens();
  return (
    <Box component="code" title={title} sx={{ fontFamily: t.font.mono, fontSize: '0.92em', color: muted ? t.muted : 'inherit', overflowWrap: 'anywhere' }}>
      {children}
    </Box>
  );
}

export function SectionTitle({ children, actions }: { children: React.ReactNode; actions?: React.ReactNode }) {
  const t = useTokens();
  return (
    <Box sx={{ display: 'flex', alignItems: 'center', gap: 1, mt: 1, flexWrap: 'wrap' }}>
      <Typography component="h2" sx={{ fontSize: t.type.section, fontWeight: 600, flex: 1 }}>
        {children}
      </Typography>
      {actions}
    </Box>
  );
}

/** Small "x ago" text with the full time in a tooltip. */
export function When({ at, now = Date.now() }: { at?: string | number | null; now?: number }) {
  if (at === null || at === undefined || at === '') return <>—</>;
  const d = new Date(typeof at === 'number' ? at : Date.parse(at));
  if (isNaN(d.getTime())) return <>—</>;
  const s = Math.round((now - d.getTime()) / 1000);
  const abs = Math.abs(s);
  const span = abs < 60 ? `${abs} s` : abs < 3600 ? `${Math.floor(abs / 60)} min` : abs < 172800 ? `${Math.floor(abs / 3600)} h` : `${Math.floor(abs / 86400)} d`;
  const txt = abs < 30 ? 'just now' : s >= 0 ? `${span} ago` : `in ${span}`;
  return <span title={d.toLocaleString()}>{txt}</span>;
}
