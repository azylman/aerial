import type { ComponentPropsWithRef, CSSProperties } from 'react';
import { cn } from '../../lib/cn';

export type StatusDotTone = 'neutral' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';
export type StatusDotSize = 'xs' | 'sm' | 'md';

export interface StatusDotProps extends ComponentPropsWithRef<'span'> {
  tone?: StatusDotTone;
  size?: StatusDotSize;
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

const SIZE_CLASSES: Record<StatusDotSize, string> = {
  xs: 'size-1.5',
  sm: 'size-2',
  md: 'size-2.5',
};

export function StatusDot({
  tone = 'neutral',
  size = 'sm',
  pulse = false,
  ring = false,
  color,
  role,
  'aria-label': ariaLabel,
  'aria-hidden': ariaHidden,
  style,
  className,
  ...props
}: StatusDotProps) {
  const isLabeled = Boolean(ariaLabel);
  const resolvedStyle = color
    ? ({ ...style, '--ae-status-dot-color': color } as CSSProperties)
    : style;

  return (
    <span
      role={role ?? (isLabeled ? 'img' : undefined)}
      aria-label={ariaLabel}
      aria-hidden={ariaHidden ?? (isLabeled ? undefined : true)}
      data-tone={tone}
      data-size={size}
      data-pulse={pulse ? 'true' : undefined}
      data-ring={ring ? 'true' : undefined}
      style={resolvedStyle}
      className={cn(
        'inline-block shrink-0 rounded-full',
        color ? 'bg-(--ae-status-dot-color)' : TONE_CLASSES[tone],
        SIZE_CLASSES[size],
        ring && 'ring-2 ring-canvas',
        pulse && 'animate-pulse motion-reduce:animate-none',
        className,
      )}
      {...props}
    />
  );
}
