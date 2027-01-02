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

export type ToggleVariant = 'segmented' | 'media';
export type ToggleSize = 'sm' | 'md';

interface ToggleGroupContextValue {
  variant: ToggleVariant;
  size: ToggleSize;
  touchTarget: boolean;
  orientation: 'horizontal' | 'vertical';
  scrollable: boolean;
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
}

const GROUP_BASE_CLASSES =
  'inline-flex min-w-0 items-center data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch data-[disabled]:pointer-events-none';

const GROUP_VARIANT_CLASSES: Record<ToggleVariant, string> = {
  segmented: cn(CONTROL_TRACK_SURFACE_CLASSES, 'rounded-full'),
  media:
    'gap-0.5 rounded-full border border-[var(--ae-media-border-subtle)] bg-[var(--ae-media-scrim-soft)] p-1 backdrop-blur-sm',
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
};

const TOGGLE_SIZE_CLASSES: Record<ToggleSize, string> = {
  sm: 'h-8 px-2.5 text-xs',
  md: 'h-9 px-3 text-sm',
};

const SCROLLABLE_HORIZONTAL_GROUP_CLASSES =
  'max-w-full overflow-x-auto overflow-y-hidden overscroll-x-contain touch-pan-x ae-scrollbar-none';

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
  orientation = 'horizontal',
  className,
  ...props
}: ToggleGroupProps) {
  const isScrollableHorizontal = scrollable && orientation === 'horizontal';
  const baseClasses = cn(
    GROUP_BASE_CLASSES,
    GROUP_VARIANT_CLASSES[variant],
    isScrollableHorizontal && SCROLLABLE_HORIZONTAL_GROUP_CLASSES,
  );
  return (
    <ToggleGroupContext.Provider value={{ variant, size, touchTarget, orientation, scrollable }}>
      <BaseToggleGroup
        orientation={orientation}
        data-variant={variant}
        data-size={size}
        data-touch-target={touchTarget ? 'true' : undefined}
        data-scrollable={isScrollableHorizontal ? 'true' : undefined}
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
