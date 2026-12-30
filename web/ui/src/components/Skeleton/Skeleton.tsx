import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type SkeletonVariant = 'line' | 'block' | 'circle';

export interface SkeletonProps extends ComponentPropsWithRef<'div'> {
  variant?: SkeletonVariant;
  count?: number;
  label?: string;
}

const PLACEHOLDER_CLASSES = 'animate-pulse bg-border motion-reduce:animate-none';

const VARIANT_CLASSES: Record<SkeletonVariant, string> = {
  line: 'h-3.5 w-full rounded',
  block: 'h-20 w-full rounded-lg',
  circle: 'size-10 shrink-0 rounded-full',
};

const WRAPPER_CLASSES: Record<SkeletonVariant, string> = {
  line: 'flex flex-col gap-2',
  block: 'flex flex-col gap-3',
  circle: 'flex flex-row flex-wrap items-center gap-2',
};

export function Skeleton({
  variant = 'line',
  count = 1,
  label,
  role,
  className,
  ...props
}: SkeletonProps) {
  const safeCount = Math.max(1, Math.floor(count));
  const computedRole = role ?? (label !== undefined ? 'status' : undefined);
  const isLive = computedRole !== undefined;

  if (safeCount === 1 && label === undefined) {
    return (
      <div
        role={computedRole}
        aria-hidden={isLive ? undefined : true}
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
      aria-hidden={isLive ? undefined : true}
      aria-busy={isLive ? true : undefined}
      data-variant={variant}
      data-count={singleLabeled ? undefined : safeCount}
      className={cn(WRAPPER_CLASSES[variant], singleLabeled ? undefined : className)}
      {...props}
    >
      {label !== undefined ? <span className="sr-only">{label}</span> : null}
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
