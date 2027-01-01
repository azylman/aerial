import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type IconBadgeTone = 'neutral' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';
export type IconBadgeSize = 'sm' | 'md';

export interface IconBadgeProps extends ComponentPropsWithRef<'span'> {
  tone?: IconBadgeTone;
  size?: IconBadgeSize;
}

const TONE_CLASSES: Record<IconBadgeTone, string> = {
  neutral: 'border-border bg-surface-elevated text-ink-muted',
  accent: 'border-accent-border bg-accent-soft text-accent',
  ok: 'border-ok-border bg-ok-soft text-ok',
  info: 'border-info-border bg-info-soft text-info',
  warn: 'border-warn-border bg-warn-soft text-warn',
  danger: 'border-danger-border bg-danger-soft text-danger',
};

const SIZE_CLASSES: Record<IconBadgeSize, string> = {
  sm: 'size-8 [&_svg]:size-4',
  md: 'size-9 [&_svg]:size-[18px]',
};

export function IconBadge({
  tone = 'neutral',
  size = 'md',
  className,
  ...props
}: IconBadgeProps) {
  return (
    <span
      data-tone={tone}
      data-size={size}
      className={cn(
        'inline-flex shrink-0 items-center justify-center rounded-md border',
        TONE_CLASSES[tone],
        SIZE_CLASSES[size],
        className,
      )}
      {...props}
    />
  );
}
