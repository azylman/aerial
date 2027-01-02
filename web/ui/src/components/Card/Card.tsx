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

export type CardHeaderProps = ComponentPropsWithRef<'div'>;
export type CardTitleProps = ComponentPropsWithRef<'div'>;
export type CardDescriptionProps = ComponentPropsWithRef<'div'>;
export type CardBodyProps = ComponentPropsWithRef<'div'>;
export type CardFooterProps = ComponentPropsWithRef<'div'>;

const VARIANT_CLASSES: Record<CardVariant, string> = {
  default: 'rounded-lg border-border bg-surface text-ink shadow-none',
  recessed: 'rounded-md border-border bg-canvas text-ink shadow-none',
};

const PADDING_CLASSES: Record<CardPadding, string> = {
  none: 'gap-0 p-0',
  default: 'gap-4 p-5',
};

function CardBase({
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

function CardHeader({ className, ...props }: CardHeaderProps) {
  return (
    <div
      data-slot="card-header"
      className={cn('flex items-start justify-between gap-3 border-b border-border pb-3', className)}
      {...props}
    />
  );
}

function CardTitle({ className, ...props }: CardTitleProps) {
  return (
    <div
      data-slot="card-title"
      className={cn('text-sm font-semibold leading-5 text-ink', className)}
      {...props}
    />
  );
}

function CardDescription({ className, ...props }: CardDescriptionProps) {
  return (
    <div
      data-slot="card-description"
      className={cn('text-xs leading-5 text-ink-muted', className)}
      {...props}
    />
  );
}

function CardBody({ className, ...props }: CardBodyProps) {
  return (
    <div
      data-slot="card-body"
      className={cn('min-w-0 flex-1', className)}
      {...props}
    />
  );
}

function CardFooter({ className, ...props }: CardFooterProps) {
  return (
    <div
      data-slot="card-footer"
      className={cn('flex items-center justify-end gap-2 border-t border-border pt-3', className)}
      {...props}
    />
  );
}

export const Card = Object.assign(CardBase, {
  Header: CardHeader,
  Title: CardTitle,
  Description: CardDescription,
  Body: CardBody,
  Footer: CardFooter,
});
