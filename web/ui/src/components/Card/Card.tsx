import type { ComponentPropsWithRef, ReactElement } from 'react';
import { useRender } from '@base-ui/react/use-render';
import { cn } from '../../lib/cn';

export type CardVariant = 'default' | 'recessed';
export type CardPadding = 'none' | 'default';

export interface CardProps extends ComponentPropsWithRef<'div'> {
  variant?: CardVariant;
  padding?: CardPadding;
  interactive?: boolean;
  selected?: boolean;
  render?: ReactElement;
}

const VARIANT_CLASSES: Record<CardVariant, string> = {
  default:
    'rounded-lg border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink shadow-md backdrop-blur-md',
  recessed: 'rounded-md border-border bg-canvas text-ink shadow-none',
};

const PADDING_CLASSES: Record<CardPadding, string> = {
  none: 'gap-0 p-0',
  default: 'gap-4 p-5',
};

export function Card({
  variant = 'default',
  padding = 'default',
  interactive = false,
  selected = false,
  render,
  className,
  children,
  ...props
}: CardProps) {
  const isNativeInteractive = render?.type === 'button' || render?.type === 'a';
  const isNativeButton = render?.type === 'button';
  const cardClassName = cn(
    'relative flex min-w-0 flex-col overflow-hidden border text-sm',
    VARIANT_CLASSES[variant],
    PADDING_CLASSES[padding],
    (interactive || isNativeInteractive) &&
      'cursor-pointer text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas',
    isNativeButton && 'disabled:cursor-not-allowed disabled:opacity-50',
    interactive &&
      cn(
        'transition-[border-color,box-shadow] duration-150 ease-out motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none',
        isNativeButton ? 'enabled:hover:border-accent-border' : 'hover:border-accent-border',
      ),
    selected && 'border-accent ring-1 ring-accent',
    className,
  );

  return useRender({
    defaultTagName: 'div',
    ...(render !== undefined ? { render } : {}),
    props: {
      'data-variant': variant,
      'data-padding': padding,
      'data-interactive': interactive ? 'true' : undefined,
      'data-selected': selected ? 'true' : undefined,
      className: cardClassName,
      ...(children !== undefined ? { children } : {}),
      ...props,
    },
  });
}
