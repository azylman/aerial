import { createContext, useContext, type ComponentPropsWithRef, type ReactElement } from 'react';
import { useRender } from '@base-ui/react/use-render';
import { cn } from '../../lib/cn';

export type CardVariant = 'default' | 'recessed' | 'inset';
export type CardElevation = 'sm' | 'md';
export type CardSize = 'sm' | 'md';
export type CardPadding = 'none' | 'xs' | 'sm' | 'md' | 'lg';
export type CardTone = 'default' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';
export type CardSurface = 'default' | 'soft';

const CardSizeContext = createContext<CardSize>('md');

export interface CardProps extends ComponentPropsWithRef<'div'> {
  variant?: CardVariant;
  elevation?: CardElevation;
  size?: CardSize;
  padding?: CardPadding;
  tone?: CardTone;
  surface?: CardSurface;
  interactive?: boolean;
  selected?: boolean;
  render?: ReactElement;
}

export interface CardHeaderProps extends ComponentPropsWithRef<'div'> {
  size?: CardSize;
}

export interface CardBodyProps extends ComponentPropsWithRef<'div'> {
  size?: CardSize;
}

export interface CardFooterProps extends ComponentPropsWithRef<'div'> {
  size?: CardSize;
}

const VARIANT_CLASSES: Record<CardVariant, string> = {
  default:
    'rounded-xl border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink backdrop-blur-[14px]',
  recessed: 'rounded-xl border-border bg-canvas text-ink shadow-none',
  inset: 'rounded-lg border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-inset)] text-ink shadow-none',
};

const ELEVATION_CLASSES: Record<CardElevation, string> = {
  sm: 'shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)]',
  md: 'shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)]',
};

const SIZE_TEXT_CLASSES: Record<CardSize, string> = {
  sm: 'text-xs',
  md: 'text-sm',
};

const PADDING_CLASSES: Record<CardPadding, string> = {
  none: 'gap-0 p-0',
  xs: 'gap-2 p-2.5',
  sm: 'gap-3 p-3.5',
  md: 'gap-4 p-5',
  lg: 'gap-5 p-6 sm:p-8',
};

const TONE_CLASSES: Record<CardTone, string> = {
  default: '',
  accent: 'border-accent-border',
  ok: 'border-ok-border',
  info: 'border-info-border',
  warn: 'border-warn-border',
  danger: 'border-danger-border',
};

const SOFT_SURFACE_CLASSES: Record<CardTone, string> = {
  default: '',
  accent: 'bg-accent-soft',
  ok: 'bg-ok-soft',
  info: 'bg-info-soft',
  warn: 'bg-warn-soft',
  danger: 'bg-danger-soft',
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

const HEADER_SIZE_CLASSES: Record<CardSize, string> = {
  sm: 'pb-2.5',
  md: 'pb-3',
};

const FOOTER_SIZE_CLASSES: Record<CardSize, string> = {
  sm: 'pt-2.5',
  md: 'pt-3',
};

export function Card({
  variant = 'default',
  elevation = 'sm',
  size = 'md',
  padding,
  tone = 'default',
  surface = 'default',
  interactive = false,
  selected = false,
  render,
  className,
  children,
  ...props
}: CardProps) {
  const resolvedPadding = padding ?? size;
  const isNativeInteractive = render?.type === 'button' || render?.type === 'a';
  const isNativeButton = render?.type === 'button';
  const cardClassName = cn(
    'relative flex min-w-0 flex-col overflow-hidden border',
    VARIANT_CLASSES[variant],
    variant === 'default' && ELEVATION_CLASSES[elevation],
    SIZE_TEXT_CLASSES[size],
    PADDING_CLASSES[resolvedPadding],
    TONE_CLASSES[tone],
    surface === 'soft' && SOFT_SURFACE_CLASSES[tone],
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

  const element = useRender({
    defaultTagName: 'div',
    ...(render !== undefined ? { render } : {}),
    props: {
      'data-variant': variant,
      'data-elevation': elevation,
      'data-size': size,
      'data-padding': resolvedPadding,
      'data-tone': tone,
      'data-surface': surface,
      'data-interactive': interactive ? 'true' : undefined,
      'data-selected': selected ? 'true' : undefined,
      className: cardClassName,
      ...(children !== undefined ? { children } : {}),
      ...props,
    },
  });

  return <CardSizeContext.Provider value={size}>{element}</CardSizeContext.Provider>;
}

export function CardHeader({ size, className, children, ...props }: CardHeaderProps) {
  const inheritedSize = useContext(CardSizeContext);
  const resolvedSize = size ?? inheritedSize;

  return (
    <div
      data-size={resolvedSize}
      className={cn(
        'flex min-w-0 items-center justify-between gap-2 border-b border-border font-semibold text-ink',
        HEADER_SIZE_CLASSES[resolvedSize],
        className,
      )}
      {...props}
    >
      {children}
    </div>
  );
}

export function CardBody({ size, className, children, ...props }: CardBodyProps) {
  const inheritedSize = useContext(CardSizeContext);
  const resolvedSize = size ?? inheritedSize;

  return (
    <div data-size={resolvedSize} className={cn('min-w-0 flex-1', className)} {...props}>
      {children}
    </div>
  );
}

export function CardFooter({ size, className, children, ...props }: CardFooterProps) {
  const inheritedSize = useContext(CardSizeContext);
  const resolvedSize = size ?? inheritedSize;

  return (
    <div
      data-size={resolvedSize}
      className={cn(
        'flex min-w-0 items-center justify-end gap-2 border-t border-border',
        FOOTER_SIZE_CLASSES[resolvedSize],
        className,
      )}
      {...props}
    >
      {children}
    </div>
  );
}
