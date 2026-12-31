import { useState, type ComponentPropsWithRef, type ReactNode } from 'react';
import { cn } from '../../lib/cn';

export type AvatarSize = 'xs' | 'sm' | 'md' | 'lg';
export type AvatarShape = 'circle' | 'rounded';

export interface AvatarProps extends Omit<ComponentPropsWithRef<'span'>, 'children'> {
  src?: string;
  alt: string;
  fallback?: ReactNode;
  size?: AvatarSize;
  shape?: AvatarShape;
}

const SIZE_CLASSES: Record<AvatarSize, string> = {
  xs: 'size-6 text-[10px]',
  sm: 'size-8 text-xs',
  md: 'size-10 text-sm',
  lg: 'size-12 text-base',
};

const SHAPE_CLASSES: Record<AvatarShape, string> = {
  circle: 'rounded-full',
  rounded: 'rounded-lg',
};

function getInitials(alt: string): string {
  const words = alt.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return '';
  if (words.length === 1) return words[0]!.slice(0, 1).toUpperCase();
  return `${words[0]!.slice(0, 1)}${words[1]!.slice(0, 1)}`.toUpperCase();
}

export function Avatar({
  src,
  alt,
  fallback,
  size = 'md',
  shape = 'circle',
  role,
  'aria-label': ariaLabel,
  className,
  ...props
}: AvatarProps) {
  const [failedSrc, setFailedSrc] = useState<string | null>(null);
  const imageSrc = src && failedSrc !== src ? src : undefined;
  const fallbackContent = fallback !== undefined ? fallback : getInitials(alt);

  return (
    <span
      role={role ?? (imageSrc ? undefined : 'img')}
      aria-label={ariaLabel ?? (imageSrc ? undefined : alt)}
      data-slot="avatar"
      data-size={size}
      data-shape={shape}
      data-state={imageSrc ? 'image' : 'fallback'}
      className={cn(
        'relative inline-flex shrink-0 items-center justify-center overflow-hidden border border-border bg-surface-elevated font-semibold text-ink-muted select-none',
        SIZE_CLASSES[size],
        SHAPE_CLASSES[shape],
        className,
      )}
      {...props}
    >
      {imageSrc ? (
        <img
          src={imageSrc}
          alt={alt}
          className="size-full object-cover"
          onError={() => setFailedSrc(imageSrc)}
        />
      ) : (
        fallbackContent
      )}
    </span>
  );
}
