import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type IconButtonVariant = 'ghost' | 'secondary' | 'danger';
export type IconButtonSize = 'sm' | 'md';

export interface IconButtonProps extends Omit<ComponentPropsWithRef<'button'>, 'aria-label'> {
  'aria-label': string;
  variant?: IconButtonVariant;
  size?: IconButtonSize;
}

const BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center rounded-lg border select-none transition-[background-color,border-color,color,opacity] duration-150 ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas disabled:pointer-events-none disabled:opacity-50 motion-reduce:transition-none';

const VARIANT_CLASSES: Record<IconButtonVariant, string> = {
  ghost:
    'border-transparent bg-transparent text-ink-muted hover:bg-surface-elevated hover:text-ink active:opacity-90',
  secondary:
    'border-border bg-surface-elevated text-ink hover:border-accent/50 hover:bg-surface active:opacity-90',
  danger: 'border-danger/40 bg-transparent text-danger hover:bg-danger/10 active:opacity-85',
};

const SIZE_CLASSES: Record<IconButtonSize, string> = {
  sm: 'size-8',
  md: 'size-9',
};

export function IconButton({
  variant = 'ghost',
  size = 'md',
  type = 'button',
  className,
  children,
  ...props
}: IconButtonProps) {
  return (
    <button
      type={type}
      data-variant={variant}
      data-size={size}
      className={cn(BASE_CLASSES, VARIANT_CLASSES[variant], SIZE_CLASSES[size], className)}
      {...props}
    >
      {children}
    </button>
  );
}
