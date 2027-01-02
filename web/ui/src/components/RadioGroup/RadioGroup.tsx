import { createContext, useContext } from 'react';
import { Radio as BaseRadio } from '@base-ui/react/radio';
import { RadioGroup as BaseRadioGroup } from '@base-ui/react/radio-group';
import { cn, mergeClassName } from '../../lib/cn';
import { CONTROL_TOUCH_TARGET_CENTERED_CLASSES } from '../../lib/styles/buttonStyles';

interface RadioGroupContextValue {
  touchTarget: boolean;
}

const RadioGroupContext = createContext<RadioGroupContextValue>({ touchTarget: false });

export interface RadioGroupProps<Value = unknown> extends BaseRadioGroup.Props<Value> {
  touchTarget?: boolean;
}
export interface RadioRootProps<Value = unknown> extends BaseRadio.Root.Props<Value> {
  touchTarget?: boolean;
}
export type RadioIndicatorProps = BaseRadio.Indicator.Props;

const GROUP_CLASSES = 'flex min-w-0 flex-col gap-2';

const COARSE_TOUCH_TARGET_CLASSES =
  "pointer-coarse:relative pointer-coarse:overflow-visible pointer-coarse:after:absolute pointer-coarse:after:top-1/2 pointer-coarse:after:left-1/2 pointer-coarse:after:min-h-11 pointer-coarse:after:min-w-11 pointer-coarse:after:-translate-x-1/2 pointer-coarse:after:-translate-y-1/2 pointer-coarse:after:content-['']";

const RADIO_ROOT_CLASSES = cn(
  'inline-flex size-4.5 shrink-0 cursor-pointer items-center justify-center rounded-full border border-border bg-surface transition-[background-color,border-color,opacity] ease-out hover:border-accent-border focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[checked]:border-accent data-[checked]:bg-accent-soft data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none',
  COARSE_TOUCH_TARGET_CLASSES,
);

const INDICATOR_DOT_CLASSES =
  'block size-2 rounded-full bg-accent transition-[opacity,transform] ease-out data-[starting-style]:scale-50 data-[starting-style]:opacity-0 data-[ending-style]:scale-50 data-[ending-style]:opacity-0 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const INDICATOR_CUSTOM_CLASSES =
  'inline-flex shrink-0 items-center justify-center text-accent transition-opacity ease-out data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

export function RadioGroup<Value = unknown>({
  touchTarget = false,
  className,
  ...props
}: RadioGroupProps<Value>) {
  return (
    <RadioGroupContext.Provider value={{ touchTarget }}>
      <BaseRadioGroup
        data-touch-target={touchTarget ? 'true' : undefined}
        className={mergeClassName(GROUP_CLASSES, className)}
        {...props}
      />
    </RadioGroupContext.Provider>
  );
}

function RadioRoot<Value = unknown>({
  touchTarget,
  className,
  render,
  ...props
}: RadioRootProps<Value>) {
  const ctx = useContext(RadioGroupContext);
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    RADIO_ROOT_CLASSES,
    resolvedTouchTarget && CONTROL_TOUCH_TARGET_CENTERED_CLASSES,
  );
  return (
    <BaseRadio.Root
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      render={render}
      className={render !== undefined ? className : mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function RadioIndicator({
  className,
  children,
  render,
  ...props
}: RadioIndicatorProps) {
  const hasCustomContent = children !== undefined || render !== undefined;
  const baseClasses = hasCustomContent ? INDICATOR_CUSTOM_CLASSES : INDICATOR_DOT_CLASSES;
  return (
    <BaseRadio.Indicator
      render={render}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {children}
    </BaseRadio.Indicator>
  );
}

export const Radio = {
  Root: RadioRoot,
  Indicator: RadioIndicator,
};
