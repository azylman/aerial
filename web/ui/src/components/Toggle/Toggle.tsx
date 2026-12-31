import { createContext, useContext } from 'react';
import { Toggle as BaseToggle } from '@base-ui/react/toggle';
import { ToggleGroup as BaseToggleGroup } from '@base-ui/react/toggle-group';
import { cn } from '../../lib/cn';

export type ToggleVariant = 'pill' | 'segmented' | 'segmented-pill' | 'boxed' | 'ghost' | 'media';
export type ToggleSize = 'xs' | 'sm' | 'md' | 'touch';

interface ToggleGroupContextValue {
  variant: ToggleVariant;
  size: ToggleSize;
  touchTarget: boolean;
  orientation: 'horizontal' | 'vertical';
}

const ToggleGroupContext = createContext<ToggleGroupContextValue | null>(null);

export interface ToggleProps extends BaseToggle.Props {
  variant?: ToggleVariant;
  size?: ToggleSize;
  touchTarget?: boolean;
}

export interface ToggleGroupProps extends BaseToggleGroup.Props {
  variant?: ToggleVariant;
  size?: ToggleSize;
  touchTarget?: boolean;
}

const GROUP_BASE_CLASSES =
  'inline-flex min-w-0 items-center data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch data-[disabled]:pointer-events-none';

const GROUP_VARIANT_CLASSES: Record<ToggleVariant, string> = {
  pill: 'flex-wrap gap-1.5',
  segmented:
    'gap-0.5 rounded-full border border-[var(--ae-control-track-border)] bg-[var(--ae-control-track-bg)] p-[3px] backdrop-blur-[18px] backdrop-saturate-[160%]',
  'segmented-pill':
    'gap-0.5 rounded-full border border-[var(--ae-control-track-border)] bg-[var(--ae-control-track-bg)] p-[3px] backdrop-blur-[18px] backdrop-saturate-[160%]',
  boxed:
    'gap-0.5 rounded-xl border border-[var(--ae-control-track-border)] bg-[var(--ae-control-track-bg)] p-[3px] backdrop-blur-[18px] backdrop-saturate-[160%]',
  ghost: 'flex-wrap gap-1',
  media:
    'gap-0.5 rounded-full border border-[rgb(var(--ae-media-ink-rgb)/0.20)] bg-[rgb(var(--ae-media-scrim-rgb)/0.72)] p-[3px] backdrop-blur-md',
};

const TOGGLE_BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 font-medium whitespace-nowrap select-none transition-[background-color,border-color,box-shadow,color,opacity,scale] duration-200 ease-[var(--ae-ease-spring)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const TOGGLE_VARIANT_CLASSES: Record<ToggleVariant, string> = {
  pill: 'rounded-full border border-border bg-surface text-ink-muted hover:border-accent-border hover:text-ink data-[pressed]:border-transparent data-[pressed]:bg-accent data-[pressed]:text-canvas',
  segmented:
    'rounded-full border border-transparent bg-transparent text-ink-muted hover:text-ink data-[pressed]:border-[var(--ae-control-segment-border)] data-[pressed]:bg-[var(--ae-control-segment-bg)] data-[pressed]:text-ink data-[pressed]:shadow-[var(--ae-control-segment-shadow)]',
  'segmented-pill':
    'rounded-full border border-transparent bg-transparent text-ink-muted hover:text-ink data-[pressed]:border-[var(--ae-control-segment-border)] data-[pressed]:bg-[var(--ae-control-segment-bg)] data-[pressed]:text-ink data-[pressed]:shadow-[var(--ae-control-segment-shadow)]',
  boxed:
    'rounded-lg border border-transparent bg-transparent text-ink-muted hover:text-ink data-[pressed]:border-[var(--ae-control-segment-border)] data-[pressed]:bg-[var(--ae-control-segment-bg)] data-[pressed]:text-ink data-[pressed]:shadow-[var(--ae-control-segment-shadow)]',
  ghost:
    'rounded-md border border-transparent bg-transparent text-ink-muted opacity-50 hover:bg-surface-elevated hover:text-ink hover:opacity-80 data-[pressed]:bg-surface-muted data-[pressed]:text-ink data-[pressed]:opacity-100 data-[pressed]:data-[disabled]:opacity-50',
  media:
    'rounded-full border border-[rgb(var(--ae-media-ink-rgb)/0.25)] bg-[rgb(var(--ae-media-scrim-rgb)/0.72)] text-[var(--ae-media-ink)] backdrop-blur-sm hover:border-[rgb(var(--ae-media-ink-rgb)/0.45)] hover:bg-[rgb(var(--ae-media-scrim-rgb)/0.88)] focus-visible:ring-offset-media-stage data-[pressed]:border-transparent data-[pressed]:bg-accent-solid data-[pressed]:text-accent-fg data-[pressed]:hover:bg-accent-solid-hover',
};

const TOGGLE_SIZE_CLASSES: Record<ToggleSize, string> = {
  xs: 'h-6 px-2 text-xs',
  sm: 'h-7 px-2.5 text-xs',
  md: 'h-8 px-3 text-sm',
  touch: 'h-12 px-4 text-base touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

const TOUCH_TARGET_BASE_CLASSES =
  "relative touch-manipulation [-webkit-tap-highlight-color:transparent] after:absolute after:content-['']";

const TOUCH_TARGET_STANDALONE_CLASSES = `${TOUCH_TARGET_BASE_CLASSES} after:top-1/2 after:left-1/2 after:min-h-12 after:min-w-12 after:-translate-x-1/2 after:-translate-y-1/2`;

const TOUCH_TARGET_HORIZONTAL_GROUP_CLASSES = `${TOUCH_TARGET_BASE_CLASSES} after:inset-x-0 after:top-1/2 after:min-h-12 after:-translate-y-1/2`;

const TOUCH_TARGET_VERTICAL_GROUP_CLASSES = `${TOUCH_TARGET_BASE_CLASSES} after:inset-y-0 after:left-1/2 after:min-w-12 after:-translate-x-1/2`;

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

export function ToggleGroup({
  variant = 'segmented',
  size = 'md',
  touchTarget = false,
  orientation = 'horizontal',
  className,
  ...props
}: ToggleGroupProps) {
  const baseClasses = cn(GROUP_BASE_CLASSES, GROUP_VARIANT_CLASSES[variant]);
  return (
    <ToggleGroupContext.Provider value={{ variant, size, touchTarget, orientation }}>
      <BaseToggleGroup
        orientation={orientation}
        data-variant={variant}
        data-size={size}
        data-touch-target={touchTarget ? 'true' : undefined}
        className={mergeClassName(baseClasses, className)}
        {...props}
      />
    </ToggleGroupContext.Provider>
  );
}

export function Toggle({
  variant,
  size,
  touchTarget,
  className,
  ...props
}: ToggleProps) {
  const group = useContext(ToggleGroupContext);
  const resolvedVariant = variant ?? group?.variant ?? 'pill';
  const resolvedSize = size ?? group?.size ?? 'md';
  const resolvedTouchTarget = touchTarget ?? group?.touchTarget ?? false;
  const touchTargetClasses = !resolvedTouchTarget
    ? undefined
    : group === null
      ? TOUCH_TARGET_STANDALONE_CLASSES
      : group.orientation === 'vertical'
        ? TOUCH_TARGET_VERTICAL_GROUP_CLASSES
        : TOUCH_TARGET_HORIZONTAL_GROUP_CLASSES;
  const baseClasses = cn(
    TOGGLE_BASE_CLASSES,
    TOGGLE_VARIANT_CLASSES[resolvedVariant],
    TOGGLE_SIZE_CLASSES[resolvedSize],
    touchTargetClasses,
  );
  return (
    <BaseToggle
      data-variant={resolvedVariant}
      data-size={resolvedSize}
      data-touch-target={resolvedTouchTarget ? 'true' : undefined}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}
