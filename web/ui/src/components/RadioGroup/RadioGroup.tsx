import { createContext, useContext } from 'react';
import { Radio as BaseRadio } from '@base-ui/react/radio';
import { RadioGroup as BaseRadioGroup } from '@base-ui/react/radio-group';
import { cn } from '../../lib/cn';

export type RadioVariant = 'inline' | 'card';

const RadioGroupContext = createContext<RadioVariant>('inline');

export interface RadioGroupProps<Value = unknown> extends BaseRadioGroup.Props<Value> {
  variant?: RadioVariant;
}

export interface RadioRootProps<Value = unknown> extends BaseRadio.Root.Props<Value> {
  variant?: RadioVariant;
}

export type RadioIndicatorProps = BaseRadio.Indicator.Props;

const GROUP_VARIANT_CLASSES: Record<RadioVariant, string> = {
  inline: 'flex min-w-0 flex-col gap-2',
  card: 'grid min-w-0 gap-2.5',
};

const RADIO_ROOT_VARIANT_CLASSES: Record<RadioVariant, string> = {
  inline:
    'inline-flex size-4.5 shrink-0 cursor-pointer items-center justify-center rounded-full border border-border bg-surface transition-[background-color,border-color,opacity] duration-150 ease-out hover:border-accent-border focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[checked]:border-accent data-[checked]:bg-accent-soft data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none',
  card:
    'flex w-full min-w-0 cursor-pointer items-start gap-3 rounded-xl border border-border bg-surface p-3.5 text-left text-ink transition-[background-color,border-color,box-shadow,opacity] duration-150 ease-out hover:border-accent-border hover:bg-surface-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[checked]:border-accent data-[checked]:bg-accent-soft data-[checked]:shadow-xs data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none',
};

const INDICATOR_DOT_CLASSES =
  'block size-2 rounded-full bg-accent transition-[opacity,transform] duration-150 ease-out data-[starting-style]:scale-50 data-[starting-style]:opacity-0 data-[ending-style]:scale-50 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const INDICATOR_CUSTOM_CLASSES =
  'inline-flex shrink-0 items-center justify-center text-accent transition-opacity duration-150 ease-out data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 motion-reduce:transition-none';

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

export function RadioGroup<Value = unknown>({
  variant = 'inline',
  className,
  ...props
}: RadioGroupProps<Value>) {
  return (
    <RadioGroupContext.Provider value={variant}>
      <BaseRadioGroup
        data-variant={variant}
        className={mergeClassName(GROUP_VARIANT_CLASSES[variant], className)}
        {...props}
      />
    </RadioGroupContext.Provider>
  );
}

function RadioRoot<Value = unknown>({
  variant,
  className,
  ...props
}: RadioRootProps<Value>) {
  const inheritedVariant = useContext(RadioGroupContext);
  const resolvedVariant = variant ?? inheritedVariant;
  return (
    <BaseRadio.Root
      data-variant={resolvedVariant}
      className={mergeClassName(RADIO_ROOT_VARIANT_CLASSES[resolvedVariant], className)}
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
