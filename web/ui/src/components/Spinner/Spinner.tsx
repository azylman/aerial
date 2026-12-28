import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type SpinnerSize = 'xs' | 'sm' | 'md' | 'lg';

export interface SpinnerProps extends ComponentPropsWithRef<'span'> {
  size?: SpinnerSize;
  label?: string;
  srOnly?: boolean;
}

const SIZE_CLASSES: Record<SpinnerSize, string> = {
  xs: 'size-3',
  sm: 'size-4',
  md: 'size-5',
  lg: 'size-7',
};

const LABEL_SIZE_CLASSES: Record<SpinnerSize, string> = {
  xs: 'text-xs',
  sm: 'text-xs',
  md: 'text-sm',
  lg: 'text-base',
};

export function Spinner({
  size = 'md',
  label,
  srOnly = true,
  role,
  className,
  ...props
}: SpinnerProps) {
  const hasLabel = label !== undefined;
  const showVisibleLabel = hasLabel && !srOnly;
  const computedRole = role ?? (hasLabel ? 'status' : undefined);
  const isLive = computedRole !== undefined;

  return (
    <span
      role={computedRole}
      aria-hidden={isLive ? undefined : true}
      data-size={size}
      className={cn(
        showVisibleLabel
          ? cn('inline-flex shrink-0 items-center gap-2 text-ink-muted', LABEL_SIZE_CLASSES[size])
          : cn('inline-flex shrink-0 items-center justify-center', SIZE_CLASSES[size]),
        className,
      )}
      {...props}
    >
      <svg
        aria-hidden="true"
        viewBox="0 0 24 24"
        fill="none"
        className={cn(
          'shrink-0 animate-spin motion-reduce:animate-none',
          showVisibleLabel ? SIZE_CLASSES[size] : 'size-full',
        )}
      >
        <circle
          className="opacity-25"
          cx="12"
          cy="12"
          r="10"
          stroke="currentColor"
          strokeWidth="3"
        />
        <path
          className="opacity-90"
          fill="currentColor"
          d="M12 2a10 10 0 0 1 10 10h-3a7 7 0 0 0-7-7V2Z"
        />
      </svg>
      {hasLabel ? <span className={srOnly ? 'sr-only' : undefined}>{label}</span> : null}
    </span>
  );
}
