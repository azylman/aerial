import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type KbdProps = ComponentPropsWithRef<'kbd'>;

export function Kbd({ className, ...props }: KbdProps) {
  return (
    <kbd
      className={cn(
        'inline-flex min-w-[1.5rem] shrink-0 items-center justify-center rounded-sm border border-border bg-surface-elevated px-1.5 py-1 font-mono text-[11px] leading-none font-semibold whitespace-nowrap text-ink-muted shadow-[0_1px_0_0_var(--ae-border)] select-none',
        className,
      )}
      {...props}
    />
  );
}
