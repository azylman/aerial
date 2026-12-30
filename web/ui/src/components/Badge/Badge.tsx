import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type BadgeTone = 'neutral' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';
export type BadgeSize = 'sm' | 'md';

export interface BadgeProps extends ComponentPropsWithRef<'span'> {
  tone?: BadgeTone;
  size?: BadgeSize;
  dot?: boolean | 'pulse';
}

const BASE_CLASSES =
  'inline-flex items-center gap-1.5 rounded-full border font-mono font-medium whitespace-nowrap tabular-nums';

const TONE_CLASSES: Record<BadgeTone, string> = {
  neutral: 'border-border bg-surface-elevated text-ink-muted',
  accent: 'border-accent/35 bg-surface text-accent dark:bg-accent/12',
  ok: 'border-ok/35 bg-surface text-ok dark:bg-ok/12',
  info: 'border-info/35 bg-surface text-info dark:bg-info/12',
  warn: 'border-warn/35 bg-surface text-warn dark:bg-warn/12',
  danger: 'border-danger/35 bg-surface text-danger dark:bg-danger/12',
};

const SIZE_CLASSES: Record<BadgeSize, string> = {
  sm: 'px-2 py-0.5 text-[11px] leading-4',
  md: 'px-2.5 py-0.5 text-xs leading-5',
};

export function Badge({
  tone = 'neutral',
  size = 'md',
  dot,
  className,
  children,
  ...props
}: BadgeProps) {
  return (
    <span
      data-tone={tone}
      data-size={size}
      className={cn(BASE_CLASSES, TONE_CLASSES[tone], SIZE_CLASSES[size], className)}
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
