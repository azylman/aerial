import { createContext, useContext } from 'react';
import { NumberField as BaseNumberField } from '@base-ui/react/number-field';
import { cn, mergeClassName } from '../../lib/cn';
import {
  INPUT_DISABLED_CLASSES,
  INPUT_FOCUS_WITHIN_CLASSES,
  INPUT_GROUP_INVALID_CLASSES,
  INPUT_HEIGHT_SIZE_CLASSES,
  INPUT_ICON_BUTTON_CLASSES,
  INPUT_INNER_CLASSES,
  INPUT_SURFACE_CLASSES,
  INPUT_TRANSITION_CLASSES,
} from '../../lib/styles/inputStyles';
import { Icon } from '../Icon/Icon';

export type NumberFieldSize = 'sm' | 'md';

interface NumberFieldContextValue {
  size: NumberFieldSize;
  touchTarget: boolean;
}

const NumberFieldContext = createContext<NumberFieldContextValue>({
  size: 'md',
  touchTarget: false,
});

export interface NumberFieldRootProps extends BaseNumberField.Root.Props {
  size?: NumberFieldSize;
  touchTarget?: boolean;
}
export interface NumberFieldGroupProps extends BaseNumberField.Group.Props {
  size?: NumberFieldSize;
  touchTarget?: boolean;
}
export interface NumberFieldInputProps extends Omit<BaseNumberField.Input.Props, 'size'> {
  size?: NumberFieldSize;
}
export interface NumberFieldIncrementProps extends BaseNumberField.Increment.Props {
  size?: NumberFieldSize;
  touchTarget?: boolean;
}
export interface NumberFieldDecrementProps extends BaseNumberField.Decrement.Props {
  size?: NumberFieldSize;
  touchTarget?: boolean;
}
export type NumberFieldScrubAreaProps = BaseNumberField.ScrubArea.Props;
export type NumberFieldScrubAreaCursorProps = BaseNumberField.ScrubAreaCursor.Props;

const ROOT_CLASSES = 'flex min-w-0 flex-col items-start gap-1.5';

const GROUP_BASE_CLASSES = cn(
  INPUT_SURFACE_CLASSES,
  INPUT_TRANSITION_CLASSES,
  INPUT_FOCUS_WITHIN_CLASSES,
  INPUT_GROUP_INVALID_CLASSES,
  INPUT_DISABLED_CLASSES,
  'inline-flex items-center overflow-hidden rounded-md [[data-motion=reduced]_&]:transition-none',
);

const GROUP_TOUCH_TARGET_CLASSES =
  'h-12 touch-manipulation [-webkit-tap-highlight-color:transparent]';

const GROUP_COARSE_POINTER_CLASSES =
  'pointer-coarse:h-11 pointer-coarse:touch-manipulation pointer-coarse:[-webkit-tap-highlight-color:transparent]';

const INPUT_BASE_CLASSES = cn(
  INPUT_INNER_CLASSES,
  'w-20 text-center font-normal tabular-nums pointer-coarse:text-base',
);

const INPUT_SIZE_CLASSES: Record<NumberFieldSize, string> = {
  sm: 'px-2 text-xs',
  md: 'px-2.5 text-sm',
};

const STEPPER_BASE_CLASSES = cn(
  INPUT_ICON_BUTTON_CLASSES,
  'h-full select-none focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset [[data-motion=reduced]_&]:transition-none',
);

const STEPPER_TOUCH_TARGET_CLASSES =
  'min-h-12 min-w-12 touch-manipulation [-webkit-tap-highlight-color:transparent]';

const STEPPER_COARSE_POINTER_CLASSES =
  'pointer-coarse:min-h-11 pointer-coarse:min-w-11 pointer-coarse:touch-manipulation pointer-coarse:[-webkit-tap-highlight-color:transparent]';

const STEPPER_SIZE_CLASSES: Record<NumberFieldSize, string> = {
  sm: 'w-7',
  md: 'w-8',
};

const SCRUB_AREA_CLASSES =
  'inline-flex cursor-ew-resize items-center gap-1 text-sm font-medium text-ink select-none data-[disabled]:cursor-default data-[disabled]:opacity-50';

const SCRUB_CURSOR_CLASSES =
  'pointer-events-none z-[var(--ae-z-tooltip)] inline-flex items-center justify-center text-ink drop-shadow-sm';

function CursorGrowIcon() {
  return (
    <svg aria-hidden="true" width="26" height="14" viewBox="0 0 26 14" fill="none">
      <path
        d="M19.5 5.5 6.49737 5.51844V2L1 6.9999L6.5 12v-3.5H19.5V12l5.5-5-5.5-5v3.5Z"
        fill="currentColor"
        stroke="var(--ae-canvas)"
        strokeWidth="1.25"
      />
    </svg>
  );
}

function NumberFieldRoot({
  size = 'md',
  touchTarget = false,
  className,
  ...props
}: NumberFieldRootProps) {
  return (
    <NumberFieldContext.Provider value={{ size, touchTarget }}>
      <BaseNumberField.Root
        data-size={size}
        data-touch-target={touchTarget ? 'true' : undefined}
        className={mergeClassName(ROOT_CLASSES, className)}
        {...props}
      />
    </NumberFieldContext.Provider>
  );
}

function NumberFieldGroup({ size, touchTarget, className, ...props }: NumberFieldGroupProps) {
  const ctx = useContext(NumberFieldContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    GROUP_BASE_CLASSES,
    INPUT_HEIGHT_SIZE_CLASSES[resolvedSize],
    resolvedTouchTarget ? GROUP_TOUCH_TARGET_CLASSES : GROUP_COARSE_POINTER_CLASSES,
  );
  return (
    <NumberFieldContext.Provider value={{ size: resolvedSize, touchTarget: resolvedTouchTarget }}>
      <BaseNumberField.Group
        data-size={resolvedSize}
        data-touch-target={resolvedTouchTarget ? 'true' : undefined}
        className={mergeClassName(baseClasses, className)}
        {...props}
      />
    </NumberFieldContext.Provider>
  );
}

function NumberFieldInput({ size, className, ...props }: NumberFieldInputProps) {
  const ctx = useContext(NumberFieldContext);
  const resolvedSize = size ?? ctx.size;
  const baseClasses = cn(
    INPUT_BASE_CLASSES,
    INPUT_SIZE_CLASSES[resolvedSize],
    ctx.touchTarget && 'text-base',
  );
  return (
    <BaseNumberField.Input
      data-size={resolvedSize}
      data-touch-target={ctx.touchTarget ? 'true' : undefined}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function NumberFieldDecrement({
  size,
  touchTarget,
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: NumberFieldDecrementProps) {
  const ctx = useContext(NumberFieldContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const isDefaultIcon = children === undefined && render === undefined;
  const baseClasses =
    render !== undefined
      ? ''
      : cn(
          STEPPER_BASE_CLASSES,
          STEPPER_SIZE_CLASSES[resolvedSize],
          resolvedTouchTarget ? STEPPER_TOUCH_TARGET_CLASSES : STEPPER_COARSE_POINTER_CLASSES,
          'border-r border-border',
        );
  return (
    <BaseNumberField.Decrement
      data-size={resolvedSize}
      data-touch-target={resolvedTouchTarget ? 'true' : undefined}
      render={render}
      aria-label={ariaLabel ?? (isDefaultIcon ? 'Decrease' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isDefaultIcon ? <Icon name="minus" size={14} /> : children}
    </BaseNumberField.Decrement>
  );
}

function NumberFieldIncrement({
  size,
  touchTarget,
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: NumberFieldIncrementProps) {
  const ctx = useContext(NumberFieldContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const isDefaultIcon = children === undefined && render === undefined;
  const baseClasses =
    render !== undefined
      ? ''
      : cn(
          STEPPER_BASE_CLASSES,
          STEPPER_SIZE_CLASSES[resolvedSize],
          resolvedTouchTarget ? STEPPER_TOUCH_TARGET_CLASSES : STEPPER_COARSE_POINTER_CLASSES,
          'border-l border-border',
        );
  return (
    <BaseNumberField.Increment
      data-size={resolvedSize}
      data-touch-target={resolvedTouchTarget ? 'true' : undefined}
      render={render}
      aria-label={ariaLabel ?? (isDefaultIcon ? 'Increase' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isDefaultIcon ? <Icon name="plus" size={14} /> : children}
    </BaseNumberField.Increment>
  );
}

function NumberFieldScrubArea({ className, ...props }: NumberFieldScrubAreaProps) {
  return (
    <BaseNumberField.ScrubArea
      className={mergeClassName(SCRUB_AREA_CLASSES, className)}
      {...props}
    />
  );
}

function NumberFieldScrubAreaCursor({
  className,
  children,
  render,
  ...props
}: NumberFieldScrubAreaCursorProps) {
  const isDefaultIcon = children === undefined && render === undefined;
  return (
    <BaseNumberField.ScrubAreaCursor
      render={render}
      className={mergeClassName(SCRUB_CURSOR_CLASSES, className)}
      {...props}
    >
      {isDefaultIcon ? <CursorGrowIcon /> : children}
    </BaseNumberField.ScrubAreaCursor>
  );
}

export const NumberField = {
  Root: NumberFieldRoot,
  Group: NumberFieldGroup,
  Input: NumberFieldInput,
  Decrement: NumberFieldDecrement,
  Increment: NumberFieldIncrement,
  ScrubArea: NumberFieldScrubArea,
  ScrubAreaCursor: NumberFieldScrubAreaCursor,
};
