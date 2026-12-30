import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type KbdSize = 'sm' | 'md';

export interface KbdProps extends ComponentPropsWithRef<'kbd'> {
  size?: KbdSize;
}

const SIZE_CLASSES: Record<KbdSize, string> = {
  sm: 'min-w-[1.25rem] px-1 py-0.5 text-[10px]',
  md: 'min-w-[1.5rem] px-1.5 py-1 text-[11px]',
};

export function Kbd({ size = 'md', className, ...props }: KbdProps) {
  return (
    <kbd
      data-size={size}
      className={cn(
        'inline-flex shrink-0 items-center justify-center rounded-sm border border-border bg-surface-elevated font-mono leading-none font-semibold whitespace-nowrap text-ink-muted shadow-[0_1px_0_0_var(--ae-border)] select-none',
        SIZE_CLASSES[size],
        className,
      )}
      {...props}
    />
  );
}
