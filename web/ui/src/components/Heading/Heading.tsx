import type { ComponentPropsWithRef, ElementType } from 'react';
import { cn } from '../../lib/cn';

export type HeadingLevel = 1 | 2 | 3 | 4 | 5 | 6;
export type HeadingAs = 'h1' | 'h2' | 'h3' | 'h4' | 'h5' | 'h6' | 'div' | 'span';
export type HeadingSize = 'xs' | 'sm' | 'md' | 'lg' | 'xl' | '2xl' | '3xl';
export type HeadingTone = 'default' | 'muted' | 'accent' | 'media';
export type HeadingAlign = 'left' | 'center' | 'right';

export interface HeadingProps extends ComponentPropsWithRef<'h2'> {
  level?: HeadingLevel;
  as?: HeadingAs;
  size?: HeadingSize;
  tone?: HeadingTone;
  align?: HeadingAlign;
  truncate?: boolean;
  mono?: boolean;
}

const BASE_CLASSES = 'font-bold tracking-tight leading-tight';

const LEVEL_TO_TAG: Record<HeadingLevel, HeadingAs> = {
  1: 'h1',
  2: 'h2',
  3: 'h3',
  4: 'h4',
  5: 'h5',
  6: 'h6',
};

const DEFAULT_SIZE_BY_LEVEL: Record<HeadingLevel, HeadingSize> = {
  1: '2xl',
  2: 'xl',
  3: 'lg',
  4: 'md',
  5: 'sm',
  6: 'xs',
};

const SIZE_CLASSES: Record<HeadingSize, string> = {
  xs: 'text-xs',
  sm: 'text-sm',
  md: 'text-base',
  lg: 'text-lg',
  xl: 'text-xl',
  '2xl': 'text-2xl',
  '3xl': 'text-3xl',
};

const TONE_CLASSES: Record<HeadingTone, string> = {
  default: 'text-ink',
  muted: 'text-ink-muted',
  accent: 'text-accent',
  media: 'text-media-ink',
};

const ALIGN_CLASSES: Record<HeadingAlign, string> = {
  left: 'text-left',
  center: 'text-center',
  right: 'text-right',
};

export function Heading({
  level = 2,
  as,
  size,
  tone = 'default',
  align,
  truncate = false,
  mono = false,
  className,
  ...props
}: HeadingProps) {
  const Component: ElementType = as ?? LEVEL_TO_TAG[level];
  const resolvedSize = size ?? DEFAULT_SIZE_BY_LEVEL[level];

  return (
    <Component
      data-slot="heading"
      data-level={level}
      data-size={resolvedSize}
      data-tone={tone}
      className={cn(
        SIZE_CLASSES[resolvedSize],
        BASE_CLASSES,
        TONE_CLASSES[tone],
        align !== undefined && ALIGN_CLASSES[align],
        truncate ? 'min-w-0 truncate' : 'text-balance',
        mono && 'font-mono',
        className,
      )}
      {...props}
    />
  );
}
