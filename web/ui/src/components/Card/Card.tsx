import { createContext, useContext, type ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type CardVariant =
  | 'default'
  | 'recessed'
  /** @deprecated Use `'default'`. */
  | 'surface'
  /** @deprecated Use `'default'`. */
  | 'elevated'
  /** @deprecated Use `'default'`. */
  | 'glass';
export type CardSize = 'sm' | 'md';
export type CardTone = 'default' | 'accent' | 'ok' | 'info' | 'warn' | 'danger';

const CardSizeContext = createContext<CardSize>('md');

export interface CardProps extends ComponentPropsWithRef<'div'> {
  variant?: CardVariant;
  size?: CardSize;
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

const DEFAULT_VARIANT_CLASSES =
  'border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)]';

const VARIANT_CLASSES: Record<CardVariant, string> = {
  default: DEFAULT_VARIANT_CLASSES,
  surface: DEFAULT_VARIANT_CLASSES,
  elevated: DEFAULT_VARIANT_CLASSES,
  glass: DEFAULT_VARIANT_CLASSES,
  recessed: 'border-border bg-canvas text-ink shadow-none',
};

const SIZE_CLASSES: Record<CardSize, string> = {
  sm: 'gap-3 p-3.5 text-xs',
  md: 'gap-4 p-5 text-sm',
};

const TONE_CLASSES: Record<CardTone, string> = {
  default: '',
  accent: 'border-accent/45',
  ok: 'border-ok/45',
  info: 'border-info/45',
  warn: 'border-warn/45',
  danger: 'border-danger/55',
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
  tone = 'default',
  interactive = false,
  selected = false,
  className,
  children,
  ...props
}: CardProps) {
  return (
    <CardSizeContext.Provider value={size}>
      <div
        data-variant={variant}
        data-size={size}
        data-tone={tone}
        data-interactive={interactive ? 'true' : undefined}
        data-selected={selected ? 'true' : undefined}
        className={cn(
          'relative flex min-w-0 flex-col overflow-hidden rounded-[14px] border',
          VARIANT_CLASSES[variant],
          SIZE_CLASSES[size],
          TONE_CLASSES[tone],
          interactive && 'transition-[border-color,box-shadow] duration-150 ease-out hover:border-accent/50',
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
