import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type AppHeaderVariant = 'bar' | 'floating' | 'transparent';
export type AppHeaderMaxWidth = 'sm' | 'md' | 'lg' | 'xl' | 'full';

export interface AppHeaderProps extends ComponentPropsWithRef<'header'> {
  variant?: AppHeaderVariant;
  sticky?: boolean;
  maxWidth?: AppHeaderMaxWidth;
  blur?: boolean;
}

const VARIANT_CLASSES: Record<AppHeaderVariant, string> = {
  bar: 'w-full min-h-14 border-b border-[var(--ae-border)] bg-[rgb(var(--ae-surface-rgb)/0.88)] text-[var(--ae-ink)] shadow-[var(--ae-glass-shadow-sm)]',
  floating:
    'mx-auto w-[calc(100%-1.5rem)] min-h-14 rounded-xl border border-[var(--ae-glass-toolbar-border)] bg-[image:var(--ae-glass-toolbar-bg)] text-[var(--ae-ink)] shadow-[var(--ae-glass-toolbar-shadow)]',
  transparent: 'mx-auto w-full min-h-14 border-b border-transparent bg-transparent text-[var(--ae-ink)]',
};

const BLUR_CLASSES: Record<AppHeaderVariant, string> = {
  bar: 'backdrop-blur-md backdrop-saturate-150',
  floating: 'backdrop-blur-[24px] backdrop-saturate-[185%]',
  transparent: 'backdrop-blur-md',
};

const MAX_WIDTH_CLASSES: Record<AppHeaderMaxWidth, string> = {
  sm: 'max-w-2xl',
  md: 'max-w-4xl',
  lg: 'max-w-6xl',
  xl: 'max-w-7xl',
  full: 'max-w-full',
};

export function AppHeader({
  variant = 'bar',
  sticky = true,
  maxWidth = 'full',
  blur,
  className,
  children,
  ...props
}: AppHeaderProps) {
  const resolvedBlur = blur ?? variant !== 'transparent';
  const constrainOuter = variant !== 'bar';

  return (
    <header
      data-slot="app-header"
      data-variant={variant}
      data-sticky={sticky ? 'true' : undefined}
      data-max-width={maxWidth}
      data-blur={resolvedBlur ? 'true' : undefined}
      className={cn(
        'shrink-0',
        sticky && 'sticky z-[var(--ae-z-header)]',
        sticky && (variant === 'floating' ? 'top-3' : 'top-0'),
        VARIANT_CLASSES[variant],
        resolvedBlur && BLUR_CLASSES[variant],
        constrainOuter && MAX_WIDTH_CLASSES[maxWidth],
        className,
      )}
      {...props}
    >
      <div
        data-slot="app-header-inner"
        className={cn(
          'mx-auto flex h-full min-h-[inherit] w-full items-center gap-3 px-4 sm:px-5',
          !constrainOuter && MAX_WIDTH_CLASSES[maxWidth],
        )}
      >
        {children}
      </div>
    </header>
  );
}
