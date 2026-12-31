import { createContext, useContext, type ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type CardVariant = 'default' | 'recessed' | 'inset';
export type CardElevation = 'sm' | 'md';
export type CardSize = 'sm' | 'md';
export type CardPadding = 'none' | 'sm' | 'md' | 'lg';
export type CardTone = 'default' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';

const CardSizeContext = createContext<CardSize>('md');

export interface CardProps extends ComponentPropsWithRef<'div'> {
  variant?: CardVariant;
  elevation?: CardElevation;
  size?: CardSize;
  padding?: CardPadding;
  tone?: CardTone;
  interactive?: boolean;
  selected?: boolean;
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

const INTERACTIVE_HOVER_BORDER_CLASSES: Record<CardTone, string> = {
  default: 'hover:border-accent-border',
  accent: 'hover:border-accent-border',
  ok: 'hover:border-ok-border',
  info: 'hover:border-info-border',
  warn: 'hover:border-warn-border',
  danger: 'hover:border-danger-border',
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
  interactive = false,
  selected = false,
  className,
  children,
  ...props
}: CardProps) {
  const resolvedPadding = padding ?? size;

  return (
    <CardSizeContext.Provider value={size}>
      <div
        data-variant={variant}
        data-elevation={elevation}
        data-size={size}
        data-padding={resolvedPadding}
        data-tone={tone}
        data-interactive={interactive ? 'true' : undefined}
        data-selected={selected ? 'true' : undefined}
        className={cn(
          'relative flex min-w-0 flex-col overflow-hidden border',
          VARIANT_CLASSES[variant],
          variant === 'default' && ELEVATION_CLASSES[elevation],
          SIZE_TEXT_CLASSES[size],
          PADDING_CLASSES[resolvedPadding],
          TONE_CLASSES[tone],
          interactive &&
            cn(
              'transition-[border-color,box-shadow] duration-150 ease-out',
              INTERACTIVE_HOVER_BORDER_CLASSES[tone],
            ),
          selected && 'border-accent ring-1 ring-accent',
          className,
        )}
        {...props}
      >
        {children}
      </div>
    </CardSizeContext.Provider>
  );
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
