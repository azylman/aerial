import type { ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type SpinnerSize = 'sm' | 'md';

export interface SpinnerProps extends ComponentPropsWithRef<'span'> {
  size?: SpinnerSize;
  label?: string;
  srOnly?: boolean;
}

const SIZE_CLASSES: Record<SpinnerSize, string> = {
  sm: 'size-4',
  md: 'size-5',
};

const LABEL_SIZE_CLASSES: Record<SpinnerSize, string> = {
  sm: 'text-xs',
  md: 'text-sm',
};

export function Spinner({
  size = 'md',
  label,
  srOnly = true,
  role,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-hidden': ariaHidden,
  className,
  ...props
}: SpinnerProps) {
  const hasLabel = Boolean(label?.trim());
  const hasAriaName = Boolean(ariaLabel?.trim() || ariaLabelledBy?.trim());
  const showVisibleLabel = hasLabel && !srOnly;
  const computedRole = role ?? (hasLabel || hasAriaName ? 'status' : undefined);
  const isLive = computedRole !== undefined;
  const resolvedAriaHidden = ariaHidden ?? (isLive || hasAriaName ? undefined : true);

  return (
    <span
      role={computedRole}
      aria-label={ariaLabel}
      aria-labelledby={ariaLabelledBy}
      aria-hidden={resolvedAriaHidden}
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
          'shrink-0 animate-spin motion-reduce:animate-none [[data-motion=reduced]_&]:animate-none',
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
