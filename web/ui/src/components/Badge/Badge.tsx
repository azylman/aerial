import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type BadgeTone = 'neutral' | 'accent' | 'ok' | 'info' | 'warn' | 'danger' | 'media';

export interface BadgeProps extends ComponentPropsWithRef<'span'> {
  tone?: BadgeTone;
  dot?: boolean | 'pulse';
}

const BASE_CLASSES =
  'inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 font-mono text-[11px] font-medium leading-4 whitespace-nowrap tabular-nums';

const TONE_CLASSES: Record<BadgeTone, string> = {
  neutral: 'border-border bg-surface-elevated text-ink-muted',
  accent: 'border-accent-border bg-surface text-accent dark:bg-accent-soft',
  ok: 'border-ok-border bg-surface text-ok dark:bg-ok-soft',
  info: 'border-info-border bg-surface text-info dark:bg-info-soft',
  warn: 'border-warn-border bg-surface text-warn dark:bg-warn-soft',
  danger: 'border-danger-border bg-surface text-danger dark:bg-danger-soft',
  media:
    'border-[rgb(var(--ae-media-ink-rgb)/0.24)] bg-[rgb(var(--ae-media-scrim-rgb)/0.80)] text-[rgb(var(--ae-media-ink-rgb)/0.96)] backdrop-blur-sm',
};

export function Badge({
  tone = 'neutral',
  dot,
  className,
  children,
  ...props
}: BadgeProps) {
  return (
    <span
      data-tone={tone}
      className={cn(BASE_CLASSES, TONE_CLASSES[tone], className)}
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
