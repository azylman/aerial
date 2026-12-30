import { useId, type ComponentPropsWithRef } from 'react';
import { cn } from '../../lib/cn';

export type BrandMarkVariant = 'gradient' | 'flat' | 'monochrome';
export type BrandMarkSize = 'xs' | 'sm' | 'md' | 'lg';

export interface BrandMarkProps extends ComponentPropsWithRef<'svg'> {
  variant?: BrandMarkVariant;
  size?: BrandMarkSize;
}

const SIZE_CLASSES: Record<BrandMarkSize, string> = {
  xs: 'size-5',
  sm: 'size-6',
  md: 'size-8',
  lg: 'size-12',
};

function EmblemPolygons() {
  return (
    <>
      <polygon points="8,17.5 32.5,30.5 39,41.5 39,48 56,74.5 42,67 39,62.5 32,72.5 8,82.5 30.5,50" />
      <polygon points="120,17.5 95.5,30.5 89,41.5 89,48 72,74.5 86,67 89,62.5 96,72.5 120,82.5 97.5,50" />
      <polygon points="42.5,25.5 64,62 85.5,25.5 85.5,45.5 64,80.5 42.5,45.5" />
      <polygon points="49.5,31.5 64,41 78.5,31.5 64,55.5" />
    </>
  );
}

export function BrandMark({
  variant = 'gradient',
  size = 'md',
  className,
  role,
  'aria-label': ariaLabel,
  'aria-hidden': ariaHidden,
  ...props
}: BrandMarkProps) {
  const id = useId();
  const bgId = `${id}-bg`;
  const accentId = `${id}-accent`;
  const isLabeled = Boolean(ariaLabel);

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 128 128"
      fill="none"
      role={role ?? (isLabeled ? 'img' : undefined)}
      aria-label={ariaLabel}
      aria-hidden={ariaHidden ?? (isLabeled ? undefined : true)}
      data-variant={variant}
      data-size={size}
      className={cn('block shrink-0', SIZE_CLASSES[size], className)}
      {...props}
    >
      {variant === 'gradient' ? (
        <>
          <defs>
            <linearGradient id={bgId} x1="0" y1="0" x2="0" y2="128" gradientUnits="userSpaceOnUse">
              <stop offset="0%" stopColor="var(--ae-canvas)" />
              <stop offset="100%" stopColor="var(--ae-surface-elevated)" />
            </linearGradient>
            <linearGradient
              id={accentId}
              x1="8"
              y1="0"
              x2="120"
              y2="0"
              gradientUnits="userSpaceOnUse"
            >
              <stop offset="0%" stopColor="var(--ae-accent)" />
              <stop offset="100%" stopColor="var(--ae-info)" />
            </linearGradient>
          </defs>
          <rect
            x="2"
            y="2"
            width="124"
            height="124"
            rx="24"
            fill={`url(#${bgId})`}
            stroke="var(--ae-border)"
            strokeWidth="1.5"
          />
          <rect x="42" y="12" width="44" height="3.5" rx="1.75" fill={`url(#${accentId})`} />
          <g transform="translate(6, 24) scale(0.90625)" fill={`url(#${accentId})`}>
            <EmblemPolygons />
          </g>
        </>
      ) : variant === 'flat' ? (
        <>
          <rect
            x="2"
            y="2"
            width="124"
            height="124"
            rx="24"
            fill="var(--ae-surface-elevated)"
            stroke="var(--ae-border)"
            strokeWidth="2"
          />
          <rect x="42" y="12" width="44" height="3.5" rx="1.75" fill="var(--ae-accent)" />
          <g transform="translate(6, 24) scale(0.90625)" fill="var(--ae-accent)">
            <EmblemPolygons />
          </g>
        </>
      ) : (
        <g transform="translate(6, 16) scale(0.90625)" fill="currentColor">
          <EmblemPolygons />
        </g>
      )}
    </svg>
  );
}
