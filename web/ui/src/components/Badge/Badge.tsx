import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type BadgeTone = 'neutral' | 'accent' | 'ok' | 'info' | 'warn' | 'danger' | 'media';

export interface BadgeProps extends ComponentPropsWithRef<'span'> {
  tone?: BadgeTone;
  dot?: boolean | 'pulse';
  mono?: boolean;
}

const BASE_CLASSES =
  'inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-xs font-medium leading-4 whitespace-nowrap tabular-nums';

const TONE_CLASSES: Record<BadgeTone, string> = {
  neutral: 'border-border bg-surface-elevated text-ink-muted',
  accent: 'border-accent-border bg-accent-soft text-accent',
  ok: 'border-ok-border bg-ok-soft text-ok',
  info: 'border-info-border bg-info-soft text-info',
  warn: 'border-warn-border bg-warn-soft text-warn',
  danger: 'border-danger-border bg-danger-soft text-danger',
  media:
    'border-[var(--ae-media-border)] bg-[var(--ae-media-scrim-strong)] text-media-ink backdrop-blur-sm',
};

export function Badge({
  tone = 'neutral',
  dot,
  mono = false,
  className,
  children,
  ...props
}: BadgeProps) {
  return (
    <span
      data-tone={tone}
      className={cn(BASE_CLASSES, TONE_CLASSES[tone], mono && 'font-mono', className)}
      {...props}
    >
      {dot ? (
        <span
          aria-hidden="true"
          data-dot={dot === 'pulse' ? 'pulse' : 'static'}
          className={cn(
            'size-1.5 shrink-0 rounded-full bg-current',
            dot === 'pulse' &&
              'animate-pulse motion-reduce:animate-none [[data-motion=reduced]_&]:animate-none',
          )}
        />
      ) : null}
      {children}
    </span>
  );
}
