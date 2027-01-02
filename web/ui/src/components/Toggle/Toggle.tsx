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

export type ToggleVariant = 'segmented' | 'media' | 'tile';
export type ToggleSize = 'sm' | 'md';

interface ToggleGroupContextValue {
  variant: ToggleVariant;
  size: ToggleSize;
  touchTarget: boolean;
  orientation: 'horizontal' | 'vertical';
  scrollable: boolean;
  wrap: boolean;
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
  scrollable?: boolean;
  wrap?: boolean;
}

const GROUP_BASE_CLASSES =
  'inline-flex min-w-0 items-center data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch data-[disabled]:pointer-events-none';

const GROUP_SIZE_CLASSES: Record<ToggleSize, string> = {
  sm: 'h-8 data-[orientation=vertical]:h-auto',
  md: 'h-9 data-[orientation=vertical]:h-auto',
};

const GROUP_VARIANT_CLASSES: Record<ToggleVariant, string> = {
  segmented: cn(CONTROL_TRACK_SURFACE_CLASSES, 'rounded-full'),
  media:
    'gap-0.5 rounded-full border border-[var(--ae-media-border-subtle)] bg-[var(--ae-media-scrim-soft)] p-1 backdrop-blur-sm',
  tile: 'gap-2.5',
};

const TOGGLE_BASE_CLASSES = cn(
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_SPRING_TRANSITION_CLASSES,
  CONTROL_FOCUS_RING_CLASSES,
  'gap-1.5 font-medium whitespace-nowrap',
);

const TOGGLE_VARIANT_CLASSES: Record<ToggleVariant, string> = {
  segmented: cn(
    'rounded-full border border-transparent bg-transparent text-ink-muted hover:text-ink',
    CONTROL_SEGMENT_PRESSED_CLASSES,
  ),
  media:
    'rounded-full border border-[var(--ae-media-border)] bg-[var(--ae-media-scrim-soft)] text-media-ink backdrop-blur-sm hover:border-[var(--ae-media-border-hover)] hover:bg-[var(--ae-media-scrim-hover)] focus-visible:ring-offset-media-stage data-[pressed]:border-transparent data-[pressed]:bg-accent-solid data-[pressed]:text-accent-fg data-[pressed]:hover:bg-accent-solid-hover',
  tile: 'rounded-md border border-border bg-canvas text-ink whitespace-normal hover:border-accent-border hover:bg-surface-muted data-[pressed]:border-accent data-[pressed]:bg-accent-soft data-[pressed]:text-ink',
};

const TOGGLE_TILE_SIZE_CLASSES = 'min-h-11 p-3.5 text-sm';

const TOGGLE_SIZE_CLASSES: Record<ToggleSize, string> = {
  sm: 'h-8 px-2.5 text-xs',
  md: 'h-9 px-3 text-sm',
};

const SCROLLABLE_HORIZONTAL_GROUP_CLASSES =
  'max-w-full overflow-x-auto overflow-y-hidden overscroll-x-contain ae-scrollbar-none';

const TOGGLE_GROUPED_HORIZONTAL_SIZE_CLASSES: Record<ToggleSize, string> = {
  sm: 'h-full px-2.5 text-xs',
  md: 'h-full px-3 text-sm',
};

const TOUCH_TARGET_HORIZONTAL_GROUP_CLASSES = cn(
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  'after:inset-x-0 after:top-1/2 after:min-h-12 after:-translate-y-1/2',
);

const TOUCH_TARGET_SCROLLABLE_HORIZONTAL_GROUP_CLASSES = cn(
  'min-h-11',
  CONTROL_TOUCH_MANIPULATION_CLASSES,
);

const TOUCH_TARGET_VERTICAL_GROUP_CLASSES = cn(
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  'min-h-11 after:inset-y-0 after:left-1/2 after:min-w-12 after:-translate-x-1/2',
);

export function ToggleGroup({
  variant = 'segmented',
  size = 'md',
  touchTarget = false,
  scrollable = false,
  wrap = false,
  orientation = 'horizontal',
  className,
  ...props
}: ToggleGroupProps) {
  const isScrollableHorizontal = scrollable && !wrap && orientation === 'horizontal';
  const useFixedGroupHeight = variant !== 'tile' && !wrap && !(isScrollableHorizontal && touchTarget);
  const baseClasses = cn(
    GROUP_BASE_CLASSES,
    GROUP_VARIANT_CLASSES[variant],
    wrap ? 'flex-wrap' : useFixedGroupHeight && GROUP_SIZE_CLASSES[size],
    isScrollableHorizontal && SCROLLABLE_HORIZONTAL_GROUP_CLASSES,
  );
  return (
    <ToggleGroupContext.Provider
      value={{ variant, size, touchTarget, orientation, scrollable: isScrollableHorizontal, wrap }}
    >
      <BaseToggleGroup
        orientation={orientation}
        data-variant={variant}
        data-size={size}
        data-touch-target={touchTarget ? 'true' : undefined}
        data-scrollable={isScrollableHorizontal ? 'true' : undefined}
        data-wrap={wrap ? 'true' : undefined}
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
  const resolvedVariant = variant ?? group?.variant ?? 'segmented';
  const resolvedSize = size ?? group?.size ?? 'md';
  const resolvedTouchTarget = touchTarget ?? group?.touchTarget ?? false;
  const touchTargetClasses = !resolvedTouchTarget
    ? undefined
    : group === null
      ? CONTROL_TOUCH_TARGET_CENTERED_CLASSES
      : group.orientation === 'vertical'
        ? TOUCH_TARGET_VERTICAL_GROUP_CLASSES
        : group.scrollable
          ? TOUCH_TARGET_SCROLLABLE_HORIZONTAL_GROUP_CLASSES
          : TOUCH_TARGET_HORIZONTAL_GROUP_CLASSES;
  const isHorizontalGroup =
    group !== null &&
    group.orientation === 'horizontal' &&
    !group.wrap &&
    !(group.scrollable && group.touchTarget);
  const sizeClasses =
    resolvedVariant === 'tile'
      ? TOGGLE_TILE_SIZE_CLASSES
      : isHorizontalGroup
        ? TOGGLE_GROUPED_HORIZONTAL_SIZE_CLASSES[resolvedSize]
        : TOGGLE_SIZE_CLASSES[resolvedSize];
  const baseClasses = cn(
    TOGGLE_BASE_CLASSES,
    TOGGLE_VARIANT_CLASSES[resolvedVariant],
    sizeClasses,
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
