import type { ComponentPropsWithRef, CSSProperties } from 'react';
import { cn } from '../../lib/cn';

export type StatusDotTone = 'neutral' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';

export interface StatusDotProps extends ComponentPropsWithRef<'span'> {
  tone?: StatusDotTone;
  pulse?: boolean;
  ring?: boolean;
  color?: string;
}

const TONE_CLASSES: Record<StatusDotTone, string> = {
  neutral: 'bg-ink-muted',
  accent: 'bg-accent',
  ok: 'bg-ok',
  info: 'bg-info',
  warn: 'bg-warn',
  danger: 'bg-danger',
};

export function StatusDot({
  tone = 'neutral',
  pulse = false,
  ring = false,
  color,
  role,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-hidden': ariaHidden,
  style,
  className,
  ...props
}: StatusDotProps) {
  const isLabeled = Boolean(ariaLabel?.trim() || ariaLabelledBy?.trim());
  const resolvedRole = role ?? (isLabeled ? 'img' : undefined);
  const resolvedAriaHidden = ariaHidden ?? (isLabeled || role === 'img' ? undefined : true);
  const resolvedStyle = color
    ? ({ ...style, '--ae-status-dot-color': color } as CSSProperties)
    : style;

  return (
    <span
      role={resolvedRole}
      aria-label={ariaLabel}
      aria-labelledby={ariaLabelledBy}
      aria-hidden={resolvedAriaHidden}
      data-tone={tone}
      data-pulse={pulse ? 'true' : undefined}
      data-ring={ring ? 'true' : undefined}
      style={resolvedStyle}
      className={cn(
        'inline-block size-2 shrink-0 rounded-full',
        color ? 'bg-(--ae-status-dot-color)' : TONE_CLASSES[tone],
        ring && 'ring-2 ring-canvas',
        pulse && 'animate-pulse motion-reduce:animate-none [[data-motion=reduced]_&]:animate-none',
        className,
      )}
      {...props}
    />
  );
}
