import { createElement, type ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type TextAs = 'p' | 'span' | 'div' | 'label' | 'strong' | 'em' | 'small' | 'code';
export type TextSize = 'xs' | 'sm' | 'base' | 'lg';
export type TextTone =
  | 'default'
  | 'muted'
  | 'subtle'
  | 'accent'
  | 'ok'
  | 'info'
  | 'warn'
  | 'danger'
  | 'media';
export type TextWeight = 'normal' | 'medium' | 'semibold' | 'bold';
export type TextAlign = 'left' | 'center' | 'right';

type TextOwnProps<T extends TextAs = 'p'> = {
  as?: T;
  size?: TextSize;
  tone?: TextTone;
  weight?: TextWeight;
  align?: TextAlign;
  mono?: boolean;
  tabular?: boolean;
  truncate?: boolean;
  uppercase?: boolean;
};

export type TextProps<T extends TextAs = 'p'> = TextOwnProps<T> &
  Omit<ComponentPropsWithRef<T>, keyof TextOwnProps<T>>;

const SIZE_CLASSES: Record<TextSize, string> = {
  xs: 'text-xs',
  sm: 'text-sm',
  base: 'text-base',
  lg: 'text-lg',
};

const TONE_CLASSES: Record<TextTone, string> = {
  default: 'text-ink',
  muted: 'text-ink-muted',
  subtle: 'text-ink-subtle',
  accent: 'text-accent',
  ok: 'text-ok',
  info: 'text-info',
  warn: 'text-warn',
  danger: 'text-danger',
  media: 'text-media-ink',
};

const WEIGHT_CLASSES: Record<TextWeight, string> = {
  normal: 'font-normal',
  medium: 'font-medium',
  semibold: 'font-semibold',
  bold: 'font-bold',
};

const ALIGN_CLASSES: Record<TextAlign, string> = {
  left: 'text-left',
  center: 'text-center',
  right: 'text-right',
};

export function Text<T extends TextAs = 'p'>({
  as,
  size = 'sm',
  tone = 'default',
  weight = 'normal',
  align,
  mono = false,
  tabular = false,
  truncate = false,
  uppercase = false,
  className,
  ...props
}: TextProps<T>) {
  return createElement(as ?? 'p', {
    'data-slot': 'text',
    'data-size': size,
    'data-tone': tone,
    'data-weight': weight,
    className: cn(
      SIZE_CLASSES[size],
      TONE_CLASSES[tone],
      WEIGHT_CLASSES[weight],
      align !== undefined && ALIGN_CLASSES[align],
      mono && 'font-mono',
      tabular && 'tabular-nums',
      truncate && 'min-w-0 truncate',
      uppercase && 'uppercase tracking-wider',
      className,
    ),
    ...props,
  });
}
