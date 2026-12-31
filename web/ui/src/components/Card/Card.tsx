import type { ComponentPropsWithRef, ReactElement } from 'react';
import { useRender } from '@base-ui/react/use-render';
import { cn } from '../../lib/cn';

export type CardVariant = 'default' | 'recessed';
export type CardPadding = 'none' | 'default';
export type CardTone = 'default' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';

export interface CardProps extends ComponentPropsWithRef<'div'> {
  variant?: CardVariant;
  padding?: CardPadding;
  tone?: CardTone;
  interactive?: boolean;
  selected?: boolean;
  render?: ReactElement;
}

export type CardHeaderProps = ComponentPropsWithRef<'div'>;
export type CardBodyProps = ComponentPropsWithRef<'div'>;
export type CardFooterProps = ComponentPropsWithRef<'div'>;

const VARIANT_CLASSES: Record<CardVariant, string> = {
  default:
    'rounded-xl border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[14px]',
  recessed: 'rounded-xl border-border bg-canvas text-ink shadow-none',
};

const PADDING_CLASSES: Record<CardPadding, string> = {
  none: 'gap-0 p-0',
  default: 'gap-4 p-5',
};

const TONE_CLASSES: Record<CardTone, string> = {
  default: '',
  accent: 'border-accent-border',
  ok: 'border-ok-border',
  info: 'border-info-border',
  warn: 'border-warn-border',
  danger: 'border-danger-border',
};

const INTERACTIVE_HOVER_BORDER_CLASSES: Record<CardTone, string> = {
  default: 'hover:border-accent-border',
  accent: 'hover:border-accent-border',
  ok: 'hover:border-ok-border',
  info: 'hover:border-info-border',
  warn: 'hover:border-warn-border',
  danger: 'hover:border-danger-border',
};

const INTERACTIVE_BUTTON_HOVER_BORDER_CLASSES: Record<CardTone, string> = {
  default: 'enabled:hover:border-accent-border',
  accent: 'enabled:hover:border-accent-border',
  ok: 'enabled:hover:border-ok-border',
  info: 'enabled:hover:border-info-border',
  warn: 'enabled:hover:border-warn-border',
  danger: 'enabled:hover:border-danger-border',
};

export function Card({
  variant = 'default',
  padding = 'default',
  tone = 'default',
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
    TONE_CLASSES[tone],
    (interactive || isNativeInteractive) &&
      'cursor-pointer text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas',
    isNativeButton && 'disabled:cursor-not-allowed disabled:opacity-55',
    interactive &&
      cn(
        'transition-[border-color,box-shadow] duration-150 ease-out',
        isNativeButton
          ? INTERACTIVE_BUTTON_HOVER_BORDER_CLASSES[tone]
          : INTERACTIVE_HOVER_BORDER_CLASSES[tone],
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
      'data-tone': tone,
      'data-interactive': interactive ? 'true' : undefined,
      'data-selected': selected ? 'true' : undefined,
      className: cardClassName,
      ...(children !== undefined ? { children } : {}),
      ...props,
    },
  });
}

export function CardHeader({ className, children, ...props }: CardHeaderProps) {
  return (
    <div
      className={cn(
        'flex min-w-0 items-center justify-between gap-2 border-b border-border pb-3 font-semibold text-ink',
        className,
      )}
      {...props}
    >
      {children}
    </div>
  );
}

export function CardBody({ className, children, ...props }: CardBodyProps) {
  return (
    <div className={cn('min-w-0 flex-1', className)} {...props}>
      {children}
    </div>
  );
}

export function CardFooter({ className, children, ...props }: CardFooterProps) {
  return (
    <div
      className={cn(
        'flex min-w-0 items-center justify-end gap-2 border-t border-border pt-3',
        className,
      )}
      {...props}
    >
      {children}
    </div>
  );
}
