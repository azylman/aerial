import { createContext, useContext, type ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type CardVariant = 'surface' | 'elevated' | 'glass' | 'recessed';
export type CardSize = 'sm' | 'md';

const CardSizeContext = createContext<CardSize>('md');

export interface CardProps extends ComponentPropsWithRef<'div'> {
  variant?: CardVariant;
  size?: CardSize;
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
  surface: 'border-border bg-surface bg-[image:var(--ae-surface-sheen)] text-ink shadow-[var(--ae-card-shadow)]',
  elevated: 'border-border bg-surface-elevated bg-[image:var(--ae-surface-sheen)] text-ink shadow-[var(--ae-card-shadow)]',
  glass:
    'border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] text-ink backdrop-blur-md shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow-sm)]',
  recessed: 'border-border bg-canvas text-ink shadow-none',
};

const SIZE_CLASSES: Record<CardSize, string> = {
  sm: 'gap-3 p-3.5 text-xs',
  md: 'gap-4 p-5 text-sm',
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
  variant = 'surface',
  size = 'md',
  className,
  children,
  ...props
}: CardProps) {
  return (
    <CardSizeContext.Provider value={size}>
      <div
        data-variant={variant}
        data-size={size}
        className={cn(
          'relative flex min-w-0 flex-col overflow-hidden rounded-[14px] border',
          VARIANT_CLASSES[variant],
          SIZE_CLASSES[size],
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
