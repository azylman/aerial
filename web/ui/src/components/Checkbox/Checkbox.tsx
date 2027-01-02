import { createContext, useContext } from 'react';
import { Checkbox as BaseCheckbox } from '@base-ui/react/checkbox';
import { CheckboxGroup as BaseCheckboxGroup } from '@base-ui/react/checkbox-group';
import { cn, mergeClassName } from '../../lib/cn';
import { CONTROL_TOUCH_TARGET_CENTERED_CLASSES } from '../../lib/styles/buttonStyles';
import { Icon } from '../Icon/Icon';

export type CheckboxSize = 'sm' | 'md';

interface CheckboxContextValue {
  size: CheckboxSize;
  touchTarget: boolean;
}

const CheckboxContext = createContext<CheckboxContextValue>({ size: 'md', touchTarget: false });

export interface CheckboxGroupProps extends BaseCheckboxGroup.Props {
  size?: CheckboxSize;
  touchTarget?: boolean;
}

export interface CheckboxRootProps extends BaseCheckbox.Root.Props {
  size?: CheckboxSize;
  touchTarget?: boolean;
}

export type CheckboxIndicatorProps = BaseCheckbox.Indicator.Props;

const GROUP_CLASSES = 'flex min-w-0 flex-col gap-2';

const ROOT_BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center rounded-md border border-border bg-surface text-accent-fg transition-[background-color,border-color,color,opacity] ease-out hover:border-accent-border focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[checked]:border-accent-solid data-[checked]:bg-accent-solid data-[checked]:text-accent-fg data-[indeterminate]:border-accent-solid data-[indeterminate]:bg-accent-solid data-[indeterminate]:text-accent-fg data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const ROOT_SIZE_CLASSES: Record<CheckboxSize, string> = {
  sm: 'size-4',
  md: 'size-4.5',
};

const INDICATOR_CLASSES =
  'inline-flex items-center justify-center text-current transition-[opacity,transform] ease-out data-[starting-style]:scale-75 data-[starting-style]:opacity-0 data-[ending-style]:scale-75 data-[ending-style]:opacity-0 motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const ICON_SIZES: Record<CheckboxSize, number> = {
  sm: 12,
  md: 14,
};

export function CheckboxGroup({
  size = 'md',
  touchTarget = false,
  className,
  ...props
}: CheckboxGroupProps) {
  return (
    <CheckboxContext.Provider value={{ size, touchTarget }}>
      <BaseCheckboxGroup
        data-size={size}
        data-touch-target={touchTarget ? 'true' : undefined}
        className={mergeClassName(GROUP_CLASSES, className)}
        {...props}
      />
    </CheckboxContext.Provider>
  );
}

function CheckboxRoot({ size, touchTarget, className, ...props }: CheckboxRootProps) {
  const ctx = useContext(CheckboxContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    ROOT_BASE_CLASSES,
    ROOT_SIZE_CLASSES[resolvedSize],
    resolvedTouchTarget && CONTROL_TOUCH_TARGET_CENTERED_CLASSES,
  );
  return (
    <CheckboxContext.Provider value={{ size: resolvedSize, touchTarget: resolvedTouchTarget }}>
      <BaseCheckbox.Root
        data-size={resolvedSize}
        data-touch-target={resolvedTouchTarget ? 'true' : undefined}
        className={mergeClassName(baseClasses, className)}
        {...props}
      />
    </CheckboxContext.Provider>
  );
}

function CheckboxIndicator({ className, children, render, ...props }: CheckboxIndicatorProps) {
  const { size: resolvedSize } = useContext(CheckboxContext);
  const isDefaultIcon = children === undefined && render === undefined;
  return (
    <BaseCheckbox.Indicator
      className={mergeClassName(INDICATOR_CLASSES, className)}
      render={
        isDefaultIcon
          ? (indicatorProps, state) => (
              <span {...indicatorProps}>
                {state.indeterminate ? (
                  <Icon name="minus" size={ICON_SIZES[resolvedSize]} />
                ) : (
                  <Icon name="check" size={ICON_SIZES[resolvedSize]} />
                )}
              </span>
            )
          : render
      }
      {...props}
    >
      {children}
    </BaseCheckbox.Indicator>
  );
}

export const Checkbox = {
  Root: CheckboxRoot,
  Indicator: CheckboxIndicator,
};
