import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type LinkVariant = 'default' | 'subtle' | 'stretched';

export interface LinkProps extends ComponentPropsWithRef<'a'> {
  variant?: LinkVariant;
  external?: boolean;
  active?: boolean;
}

const BASE_CLASSES =
  'transition-colors motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const FOCUS_RING_CLASSES =
  'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas';

const VARIANT_CLASSES: Record<LinkVariant, string> = {
  default: `${FOCUS_RING_CLASSES} text-accent underline decoration-accent-border underline-offset-2 hover:decoration-accent`,
  subtle: `${FOCUS_RING_CLASSES} text-ink-muted no-underline underline-offset-2 hover:text-ink hover:underline`,
  stretched:
    "no-underline after:absolute after:inset-0 after:content-[''] focus-visible:outline-none focus-visible:after:rounded-lg focus-visible:after:ring-2 focus-visible:after:ring-accent focus-visible:after:ring-inset",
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
        className,
      )}
      {...props}
    />
  );
}
