import { createContext, useContext, type ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type CardVariant = 'default' | 'recessed';
export type CardSize = 'sm' | 'md';
export type CardPadding = 'none' | 'sm' | 'md' | 'lg';
export type CardTone = 'default' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';

const CardSizeContext = createContext<CardSize>('md');

export interface CardProps extends ComponentPropsWithRef<'div'> {
  variant?: CardVariant;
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
    'rounded-xl border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)] backdrop-blur-[14px]',
  recessed: 'rounded-xl border-border bg-canvas text-ink shadow-none',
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
        data-size={size}
        data-padding={resolvedPadding}
        data-tone={tone}
        data-interactive={interactive ? 'true' : undefined}
        data-selected={selected ? 'true' : undefined}
        className={cn(
          'relative flex min-w-0 flex-col overflow-hidden border',
          VARIANT_CLASSES[variant],
          SIZE_TEXT_CLASSES[size],
          PADDING_CLASSES[resolvedPadding],
          TONE_CLASSES[tone],
          interactive && 'transition-[border-color,box-shadow] duration-150 ease-out hover:border-accent-border',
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
