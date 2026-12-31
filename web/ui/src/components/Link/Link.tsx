import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type LinkVariant = 'default' | 'subtle' | 'nav' | 'skip' | 'stretched';

export interface LinkProps extends ComponentPropsWithRef<'a'> {
  variant?: LinkVariant;
  external?: boolean;
  active?: boolean;
}

const BASE_CLASSES = 'transition-colors duration-150 motion-reduce:transition-none';

const FOCUS_RING_CLASSES =
  'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas';

const VARIANT_CLASSES: Record<LinkVariant, string> = {
  default: `${FOCUS_RING_CLASSES} text-accent underline decoration-accent-border underline-offset-2 hover:decoration-accent`,
  subtle: `${FOCUS_RING_CLASSES} text-ink-muted no-underline underline-offset-2 hover:text-ink hover:underline`,
  nav: `${FOCUS_RING_CLASSES} inline-flex items-center gap-2 rounded-md px-2.5 py-1.5 text-sm font-medium no-underline`,
  skip: `${FOCUS_RING_CLASSES} sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-[var(--ae-z-tooltip)] focus:inline-flex focus:items-center focus:rounded-md focus:border focus:border-border focus:bg-surface-elevated focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-ink focus:shadow-[var(--ae-glass-shadow-sm)] focus:no-underline`,
  stretched:
    "no-underline after:absolute after:inset-0 after:content-[''] focus-visible:outline-none focus-visible:after:rounded-xl focus-visible:after:ring-2 focus-visible:after:ring-accent focus-visible:after:ring-inset",
};

const NAV_STATE_CLASSES = {
  active: 'bg-accent-soft text-accent',
  inactive: 'text-ink-muted hover:bg-surface-muted hover:text-ink',
};

function mergeExternalRel(rel?: string): string {
  const tokens = new Set((rel ?? '').split(/\s+/).filter(Boolean));
  tokens.add('noopener');
  tokens.add('noreferrer');
  return Array.from(tokens).join(' ');
}

export function Link({
  variant = 'default',
  external = false,
  active = false,
  target,
  rel,
  'aria-current': ariaCurrent,
  className,
  ...props
}: LinkProps) {
  const resolvedTarget = target ?? (external ? '_blank' : undefined);
  const resolvedRel = external ? mergeExternalRel(rel) : rel;
  const resolvedAriaCurrent = ariaCurrent ?? (active ? 'page' : undefined);

  return (
    <a
      data-slot="link"
      data-variant={variant}
      data-active={active ? 'true' : undefined}
      data-external={external ? 'true' : undefined}
      target={resolvedTarget}
      rel={resolvedRel}
      aria-current={resolvedAriaCurrent}
      className={cn(
        BASE_CLASSES,
        VARIANT_CLASSES[variant],
        variant === 'nav' && (active ? NAV_STATE_CLASSES.active : NAV_STATE_CLASSES.inactive),
        className,
      )}
      {...props}
    />
  );
}
