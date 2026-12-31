import { Radio as BaseRadio } from '@base-ui/react/radio';
import { RadioGroup as BaseRadioGroup } from '@base-ui/react/radio-group';
import { mergeClassName } from '../../lib/cn';

export type RadioGroupProps<Value = unknown> = BaseRadioGroup.Props<Value>;
export type RadioRootProps<Value = unknown> = BaseRadio.Root.Props<Value>;
export type RadioIndicatorProps = BaseRadio.Indicator.Props;

const GROUP_CLASSES = 'flex min-w-0 flex-col gap-2';

const RADIO_ROOT_CLASSES =
  'inline-flex size-4.5 shrink-0 cursor-pointer items-center justify-center rounded-full border border-border bg-surface transition-[background-color,border-color,opacity] duration-150 ease-out hover:border-accent-border focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[checked]:border-accent data-[checked]:bg-accent-soft data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const INDICATOR_DOT_CLASSES =
  'block size-2 rounded-full bg-accent transition-[opacity,transform] duration-150 ease-out data-[starting-style]:scale-50 data-[starting-style]:opacity-0 data-[ending-style]:scale-50 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const INDICATOR_CUSTOM_CLASSES =
  'inline-flex shrink-0 items-center justify-center text-accent transition-opacity duration-150 ease-out data-[starting-style]:opacity-0 data-[ending-style]:opacity-0 motion-reduce:transition-none';

export function RadioGroup<Value = unknown>({ className, ...props }: RadioGroupProps<Value>) {
  return <BaseRadioGroup className={mergeClassName(GROUP_CLASSES, className)} {...props} />;
}

function RadioRoot<Value = unknown>({ className, render, ...props }: RadioRootProps<Value>) {
  return (
    <BaseRadio.Root
      render={render}
      className={render !== undefined ? className : mergeClassName(RADIO_ROOT_CLASSES, className)}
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
