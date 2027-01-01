import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type KbdProps = ComponentPropsWithRef<'kbd'>;

export function Kbd({ className, ...props }: KbdProps) {
  return (
    <kbd
      className={cn(
        'inline-flex min-w-6 shrink-0 items-center justify-center rounded-md border border-border bg-surface-elevated px-1.5 py-1 font-mono text-xs leading-none font-semibold whitespace-nowrap text-ink-muted shadow-sm select-none',
        className,
      )}
      {...props}
    />
  );
}
