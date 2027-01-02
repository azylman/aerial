import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type SkeletonVariant = 'line' | 'block';

export interface SkeletonProps extends ComponentPropsWithRef<'div'> {
  variant?: SkeletonVariant;
  count?: number;
  label?: string;
}

const PLACEHOLDER_CLASSES =
  'animate-pulse bg-border motion-reduce:animate-none [[data-motion=reduced]_&]:animate-none';

const VARIANT_CLASSES: Record<SkeletonVariant, string> = {
  line: 'h-3.5 w-full rounded-md',
  block: 'h-20 w-full rounded-md',
};

const WRAPPER_CLASSES: Record<SkeletonVariant, string> = {
  line: 'flex flex-col gap-2',
  block: 'flex flex-col gap-3',
};

export function Skeleton({
  variant = 'line',
  count = 1,
  label,
  role,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-hidden': ariaHidden,
  className,
  ...props
}: SkeletonProps) {
  const safeCount = Math.max(1, Math.floor(count));
  const hasLabel = Boolean(label?.trim());
  const hasAriaName = Boolean(ariaLabel?.trim() || ariaLabelledBy?.trim());
  const computedRole = role ?? (hasLabel || hasAriaName ? 'status' : undefined);
  const isLive = computedRole !== undefined;
  const resolvedAriaHidden = ariaHidden ?? (isLive || hasAriaName ? undefined : true);

  if (safeCount === 1 && !hasLabel) {
    return (
      <div
        role={computedRole}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledBy}
        aria-hidden={resolvedAriaHidden}
        aria-busy={isLive ? true : undefined}
        data-variant={variant}
        className={cn(PLACEHOLDER_CLASSES, VARIANT_CLASSES[variant], className)}
        {...props}
      />
    );
  }

  const singleLabeled = safeCount === 1;

  return (
    <div
      role={computedRole}
      aria-label={ariaLabel}
      aria-labelledby={ariaLabelledBy}
      aria-hidden={resolvedAriaHidden}
      aria-busy={isLive ? true : undefined}
      data-variant={variant}
      data-count={singleLabeled ? undefined : safeCount}
      className={cn(WRAPPER_CLASSES[variant], singleLabeled ? undefined : className)}
      {...props}
    >
      {hasLabel ? <span className="sr-only">{label}</span> : null}
      {Array.from({ length: safeCount }, (_, index) => (
        <span
          key={index}
          aria-hidden="true"
          data-slot="skeleton-item"
          className={cn(
            PLACEHOLDER_CLASSES,
            VARIANT_CLASSES[variant],
            singleLabeled ? className : undefined,
          )}
        />
      ))}
    </div>
  );
}
