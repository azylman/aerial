import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type AppHeaderMaxWidth = 'default' | 'full';

export interface AppHeaderProps extends ComponentPropsWithRef<'header'> {
  sticky?: boolean;
  maxWidth?: AppHeaderMaxWidth;
}

const BAR_CLASSES =
  'w-full min-h-14 border-b border-[var(--ae-border)] bg-[rgb(var(--ae-surface-rgb)/0.88)] text-[var(--ae-ink)] shadow-[var(--ae-glass-shadow-sm)] backdrop-blur-md backdrop-saturate-150';

const MAX_WIDTH_CLASSES: Record<AppHeaderMaxWidth, string> = {
  default: 'max-w-7xl',
  full: 'max-w-full',
};

export function AppHeader({
  sticky = true,
  maxWidth = 'full',
  className,
  children,
  ...props
}: AppHeaderProps) {
  return (
    <header
      data-slot="app-header"
      data-sticky={sticky ? 'true' : undefined}
      data-max-width={maxWidth}
      className={cn(
        'shrink-0',
        sticky && 'sticky top-0 z-[var(--ae-z-header)]',
        BAR_CLASSES,
        className,
      )}
      {...props}
    >
      <div
        data-slot="app-header-inner"
        className={cn(
          'mx-auto flex h-full min-h-[inherit] w-full items-center gap-3 px-4 sm:px-5',
          MAX_WIDTH_CLASSES[maxWidth],
        )}
      >
        {children}
      </div>
    </header>
  );
}
