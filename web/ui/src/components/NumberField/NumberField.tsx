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

export type NumberFieldSize = 'sm' | 'md';

const NumberFieldSizeContext = createContext<NumberFieldSize>('md');

export interface NumberFieldRootProps extends BaseNumberField.Root.Props {
  size?: NumberFieldSize;
}
export interface NumberFieldGroupProps extends BaseNumberField.Group.Props {
  size?: NumberFieldSize;
}
export interface NumberFieldInputProps extends Omit<BaseNumberField.Input.Props, 'size'> {
  size?: NumberFieldSize;
}
export interface NumberFieldIncrementProps extends BaseNumberField.Increment.Props {
  size?: NumberFieldSize;
}
export interface NumberFieldDecrementProps extends BaseNumberField.Decrement.Props {
  size?: NumberFieldSize;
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
  'inline-flex items-center overflow-hidden rounded-md',
);

const INPUT_BASE_CLASSES = cn(
  INPUT_INNER_CLASSES,
  'w-20 text-center font-normal tabular-nums',
);

const INPUT_SIZE_CLASSES: Record<NumberFieldSize, string> = {
  sm: 'px-2 text-xs',
  md: 'px-2.5 text-sm',
};

const STEPPER_BASE_CLASSES = cn(
  INPUT_ICON_BUTTON_CLASSES,
  'h-full select-none focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset',
);

const STEPPER_SIZE_CLASSES: Record<NumberFieldSize, string> = {
  sm: 'w-7',
  md: 'w-8',
};

const SCRUB_AREA_CLASSES =
  'inline-flex cursor-ew-resize items-center gap-1 text-sm font-medium text-ink select-none data-[disabled]:cursor-default data-[disabled]:opacity-50';

const SCRUB_CURSOR_CLASSES =
  'pointer-events-none z-[var(--ae-z-tooltip)] inline-flex items-center justify-center text-ink drop-shadow-sm';

function MinusIcon() {
  return (
    <svg aria-hidden="true" className="size-3.5" viewBox="0 0 24 24" fill="none">
      <path d="M5 12h14" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
    </svg>
  );
}

function PlusIcon() {
  return (
    <svg aria-hidden="true" className="size-3.5" viewBox="0 0 24 24" fill="none">
      <path d="M12 5v14M5 12h14" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
    </svg>
  );
}

function CursorGrowIcon() {
  return (
    <svg aria-hidden="true" width="26" height="14" viewBox="0 0 24 14" fill="none">
      <path
        d="M19.5 5.5 6.49737 5.51844V2L1 6.9999L6.5 12v-3.5H19.5V12l5.5-5-5.5-5v3.5Z"
        fill="currentColor"
        stroke="var(--ae-canvas)"
        strokeWidth="1.25"
      />
    </svg>
  );
}

function NumberFieldRoot({ size = 'md', className, ...props }: NumberFieldRootProps) {
  return (
    <NumberFieldSizeContext.Provider value={size}>
      <BaseNumberField.Root
        data-size={size}
        className={mergeClassName(ROOT_CLASSES, className)}
        {...props}
      />
    </NumberFieldSizeContext.Provider>
  );
}

function NumberFieldGroup({ size, className, ...props }: NumberFieldGroupProps) {
  const inheritedSize = useContext(NumberFieldSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(GROUP_BASE_CLASSES, INPUT_HEIGHT_SIZE_CLASSES[resolvedSize]);
  return (
    <NumberFieldSizeContext.Provider value={resolvedSize}>
      <BaseNumberField.Group
        data-size={resolvedSize}
        className={mergeClassName(baseClasses, className)}
        {...props}
      />
    </NumberFieldSizeContext.Provider>
  );
}

function NumberFieldInput({ size, className, ...props }: NumberFieldInputProps) {
  const inheritedSize = useContext(NumberFieldSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(INPUT_BASE_CLASSES, INPUT_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseNumberField.Input
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function NumberFieldDecrement({
  size,
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: NumberFieldDecrementProps) {
  const inheritedSize = useContext(NumberFieldSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const isDefaultIcon = children === undefined && render === undefined;
  const baseClasses =
    render !== undefined
      ? ''
      : cn(STEPPER_BASE_CLASSES, STEPPER_SIZE_CLASSES[resolvedSize], 'border-r border-border');
  return (
    <BaseNumberField.Decrement
      data-size={resolvedSize}
      render={render}
      aria-label={ariaLabel ?? (isDefaultIcon ? 'Decrease' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isDefaultIcon ? <MinusIcon /> : children}
    </BaseNumberField.Decrement>
  );
}

function NumberFieldIncrement({
  size,
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: NumberFieldIncrementProps) {
  const inheritedSize = useContext(NumberFieldSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const isDefaultIcon = children === undefined && render === undefined;
  const baseClasses =
    render !== undefined
      ? ''
      : cn(STEPPER_BASE_CLASSES, STEPPER_SIZE_CLASSES[resolvedSize], 'border-l border-border');
  return (
    <BaseNumberField.Increment
      data-size={resolvedSize}
      render={render}
      aria-label={ariaLabel ?? (isDefaultIcon ? 'Increase' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isDefaultIcon ? <PlusIcon /> : children}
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
