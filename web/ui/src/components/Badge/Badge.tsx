import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type BadgeTone = 'neutral' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';
export type BadgeSize = 'xs' | 'sm' | 'md';
export type BadgeShape = 'pill' | 'square';
export type BadgeSurface = 'default' | 'media' | 'media-strong';

export interface BadgeProps extends ComponentPropsWithRef<'span'> {
  tone?: BadgeTone;
  size?: BadgeSize;
  shape?: BadgeShape;
  surface?: BadgeSurface;
  dot?: boolean | 'pulse';
}

const BASE_CLASSES =
  'inline-flex items-center gap-1.5 border font-mono font-medium whitespace-nowrap tabular-nums';

const SHAPE_CLASSES: Record<BadgeShape, string> = {
  pill: 'rounded-full',
  square: 'rounded-md',
};

const TONE_CLASSES: Record<BadgeTone, string> = {
  neutral: 'border-border bg-surface-elevated text-ink-muted',
  accent: 'border-accent-border bg-surface text-accent dark:bg-accent-soft',
  ok: 'border-ok-border bg-surface text-ok dark:bg-ok-soft',
  info: 'border-info-border bg-surface text-info dark:bg-info-soft',
  warn: 'border-warn-border bg-surface text-warn dark:bg-warn-soft',
  danger: 'border-danger-border bg-surface text-danger dark:bg-danger-soft',
};

const SURFACE_CLASSES: Record<Exclude<BadgeSurface, 'default'>, string> = {
  media:
    'border-[rgb(var(--ae-media-ink-rgb)/0.20)] bg-[rgb(var(--ae-media-scrim-rgb)/0.68)] text-[rgb(var(--ae-media-ink-rgb)/0.94)] backdrop-blur-sm',
  'media-strong':
    'border-[rgb(var(--ae-media-ink-rgb)/0.28)] bg-[rgb(var(--ae-media-scrim-rgb)/0.86)] text-[var(--ae-media-ink)] backdrop-blur-sm',
};

const SIZE_CLASSES: Record<BadgeSize, string> = {
  xs: 'px-1.5 py-0 text-[10px] leading-4',
  sm: 'px-2 py-0.5 text-[11px] leading-4',
  md: 'px-2.5 py-0.5 text-xs leading-5',
};

export function Badge({
  tone = 'neutral',
  size = 'md',
  shape = 'pill',
  surface = 'default',
  dot,
  className,
  children,
  ...props
}: BadgeProps) {
  return (
    <span
      data-tone={tone}
      data-size={size}
      data-shape={shape}
      data-surface={surface}
      className={cn(
        BASE_CLASSES,
        SHAPE_CLASSES[shape],
        surface === 'default' ? TONE_CLASSES[tone] : SURFACE_CLASSES[surface],
        SIZE_CLASSES[size],
        className,
      )}
      {...props}
    >
      {dot ? (
        <span
          aria-hidden="true"
          data-dot={dot === 'pulse' ? 'pulse' : 'static'}
          className={cn(
            'size-1.5 shrink-0 rounded-full bg-current',
            dot === 'pulse' && 'animate-pulse',
          )}
        />
      ) : null}
      {children}
    </span>
  );
}
