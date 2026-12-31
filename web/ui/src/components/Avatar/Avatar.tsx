import { useState, type ComponentPropsWithRef, type ReactNode } from 'react';
import { cn } from '../../lib/cn';

export type AvatarSize = 'sm' | 'md';

export interface AvatarProps extends Omit<ComponentPropsWithRef<'span'>, 'children'> {
  src?: string;
  alt: string;
  fallback?: ReactNode;
  size?: AvatarSize;
}

const SIZE_CLASSES: Record<AvatarSize, string> = {
  sm: 'size-8 text-xs',
  md: 'size-10 text-sm',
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
      data-state={imageSrc ? 'image' : 'fallback'}
      className={cn(
        'relative inline-flex shrink-0 items-center justify-center overflow-hidden rounded-full border border-border bg-surface-elevated font-semibold text-ink-muted select-none',
        SIZE_CLASSES[size],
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
