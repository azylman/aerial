import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type IconBadgeTone = 'neutral' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';
export type IconBadgeSize = 'xs' | 'sm' | 'md' | 'lg' | 'xl';
export type IconBadgeShape = 'rounded' | 'circle';

export interface IconBadgeProps extends ComponentPropsWithRef<'span'> {
  tone?: IconBadgeTone;
  size?: IconBadgeSize;
  shape?: IconBadgeShape;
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
  xs: 'size-6 [&_svg]:size-3.5',
  sm: 'size-8 [&_svg]:size-4',
  md: 'size-9 [&_svg]:size-[18px]',
  lg: 'size-11 [&_svg]:size-5',
  xl: 'size-16 [&_svg]:size-8',
};

const SHAPE_CLASSES: Record<IconBadgeShape, string> = {
  rounded: 'rounded-lg',
  circle: 'rounded-full',
};

export function IconBadge({
  tone = 'neutral',
  size = 'md',
  shape = 'rounded',
  className,
  ...props
}: IconBadgeProps) {
  const shapeClass = shape === 'rounded' && size === 'xl' ? 'rounded-xl' : SHAPE_CLASSES[shape];
  return (
    <span
      data-tone={tone}
      data-size={size}
      data-shape={shape}
      className={cn(
        'inline-flex shrink-0 items-center justify-center border',
        TONE_CLASSES[tone],
        SIZE_CLASSES[size],
        shapeClass,
        className,
      )}
      {...props}
    />
  );
}
