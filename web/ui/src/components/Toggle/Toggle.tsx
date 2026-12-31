import { createContext, useContext } from 'react';
import { Toggle as BaseToggle } from '@base-ui/react/toggle';
import { ToggleGroup as BaseToggleGroup } from '@base-ui/react/toggle-group';
import { cn, mergeClassName } from '../../lib/cn';
import {
  CONTROL_FOCUS_RING_CLASSES,
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_SEGMENT_PRESSED_CLASSES,
  CONTROL_SPRING_TRANSITION_CLASSES,
  CONTROL_TOUCH_MANIPULATION_CLASSES,
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  CONTROL_TOUCH_TARGET_CENTERED_CLASSES,
  CONTROL_TRACK_SURFACE_CLASSES,
} from '../../lib/styles/buttonStyles';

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
  segmented: cn(CONTROL_TRACK_SURFACE_CLASSES, 'rounded-full'),
  'segmented-pill': cn(CONTROL_TRACK_SURFACE_CLASSES, 'rounded-full'),
  boxed: cn(CONTROL_TRACK_SURFACE_CLASSES, 'rounded-xl'),
  ghost: 'flex-wrap gap-1',
  media:
    'gap-0.5 rounded-full border border-[rgb(var(--ae-media-ink-rgb)/0.20)] bg-[rgb(var(--ae-media-scrim-rgb)/0.72)] p-[3px] backdrop-blur-md',
};

const TOGGLE_BASE_CLASSES = cn(
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_SPRING_TRANSITION_CLASSES,
  CONTROL_FOCUS_RING_CLASSES,
  'gap-1.5 font-medium whitespace-nowrap',
);

const TOGGLE_VARIANT_CLASSES: Record<ToggleVariant, string> = {
  pill: 'rounded-full border border-border bg-surface text-ink-muted hover:border-accent-border hover:text-ink data-[pressed]:border-transparent data-[pressed]:bg-accent data-[pressed]:text-canvas',
  segmented: cn(
    'rounded-full border border-transparent bg-transparent text-ink-muted hover:text-ink',
    CONTROL_SEGMENT_PRESSED_CLASSES,
  ),
  'segmented-pill': cn(
    'rounded-full border border-transparent bg-transparent text-ink-muted hover:text-ink',
    CONTROL_SEGMENT_PRESSED_CLASSES,
  ),
  boxed: cn(
    'rounded-lg border border-transparent bg-transparent text-ink-muted hover:text-ink',
    CONTROL_SEGMENT_PRESSED_CLASSES,
  ),
  ghost:
    'rounded-md border border-transparent bg-transparent text-ink-muted opacity-50 hover:bg-surface-elevated hover:text-ink hover:opacity-80 data-[pressed]:bg-surface-muted data-[pressed]:text-ink data-[pressed]:opacity-100 data-[pressed]:data-[disabled]:opacity-50',
  media:
    'rounded-full border border-[rgb(var(--ae-media-ink-rgb)/0.25)] bg-[rgb(var(--ae-media-scrim-rgb)/0.72)] text-[var(--ae-media-ink)] backdrop-blur-sm hover:border-[rgb(var(--ae-media-ink-rgb)/0.45)] hover:bg-[rgb(var(--ae-media-scrim-rgb)/0.88)] focus-visible:ring-offset-media-stage data-[pressed]:border-transparent data-[pressed]:bg-accent-solid data-[pressed]:text-accent-fg data-[pressed]:hover:bg-accent-solid-hover',
};

const TOGGLE_SIZE_CLASSES: Record<ToggleSize, string> = {
  xs: 'h-6 px-2 text-xs',
  sm: 'h-7 px-2.5 text-xs',
  md: 'h-8 px-3 text-sm',
  touch: cn('h-12 px-4 text-base', CONTROL_TOUCH_MANIPULATION_CLASSES),
};

const TOUCH_TARGET_HORIZONTAL_GROUP_CLASSES = cn(
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  'after:inset-x-0 after:top-1/2 after:min-h-12 after:-translate-y-1/2',
);

const TOUCH_TARGET_VERTICAL_GROUP_CLASSES = cn(
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  'after:inset-y-0 after:left-1/2 after:min-w-12 after:-translate-x-1/2',
);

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
      ? CONTROL_TOUCH_TARGET_CENTERED_CLASSES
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
