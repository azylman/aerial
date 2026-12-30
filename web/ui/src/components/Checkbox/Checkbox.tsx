import { createContext, useContext } from 'react';
import { Checkbox as BaseCheckbox } from '@base-ui/react/checkbox';
import { CheckboxGroup as BaseCheckboxGroup } from '@base-ui/react/checkbox-group';
import { cn } from '../../lib/cn';

export type CheckboxSize = 'sm' | 'md' | 'touch';

const CheckboxSizeContext = createContext<CheckboxSize>('md');

export interface CheckboxGroupProps extends BaseCheckboxGroup.Props {
  size?: CheckboxSize;
}

export interface CheckboxRootProps extends BaseCheckbox.Root.Props {
  size?: CheckboxSize;
}

export type CheckboxIndicatorProps = BaseCheckbox.Indicator.Props;

const GROUP_CLASSES = 'flex min-w-0 flex-col gap-2';

const ROOT_BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center border border-border bg-surface text-accent-fg transition-[background-color,border-color,color,opacity] duration-150 ease-out hover:border-accent-border focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[checked]:border-accent-solid data-[checked]:bg-accent-solid data-[checked]:text-accent-fg data-[indeterminate]:border-accent-solid data-[indeterminate]:bg-accent-solid data-[indeterminate]:text-accent-fg data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const ROOT_SIZE_CLASSES: Record<CheckboxSize, string> = {
  sm: 'size-4 rounded-sm',
  md: 'size-4.5 rounded-sm',
  touch: 'size-6 rounded-md touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

const INDICATOR_CLASSES =
  'inline-flex items-center justify-center text-current transition-[opacity,transform] duration-150 ease-out data-[starting-style]:scale-75 data-[starting-style]:opacity-0 data-[ending-style]:scale-75 data-[ending-style]:opacity-0 motion-reduce:transition-none';

const ICON_SIZE_CLASSES: Record<CheckboxSize, string> = {
  sm: 'size-3',
  md: 'size-3.5',
  touch: 'size-4',
};

function CheckIcon({ size }: { size: CheckboxSize }) {
  return (
    <svg aria-hidden="true" className={ICON_SIZE_CLASSES[size]} viewBox="0 0 24 24" fill="none">
      <path
        d="m5 12 4.5 4.5L19 7"
        stroke="currentColor"
        strokeWidth="2.5"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function IndeterminateIcon({ size }: { size: CheckboxSize }) {
  return (
    <svg aria-hidden="true" className={ICON_SIZE_CLASSES[size]} viewBox="0 0 24 24" fill="none">
      <path d="M6 12h12" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" />
    </svg>
  );
}

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

export function CheckboxGroup({ size = 'md', className, ...props }: CheckboxGroupProps) {
  return (
    <CheckboxSizeContext.Provider value={size}>
      <BaseCheckboxGroup
        data-size={size}
        className={mergeClassName(GROUP_CLASSES, className)}
        {...props}
      />
    </CheckboxSizeContext.Provider>
  );
}

function CheckboxRoot({ size, className, ...props }: CheckboxRootProps) {
  const inheritedSize = useContext(CheckboxSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(ROOT_BASE_CLASSES, ROOT_SIZE_CLASSES[resolvedSize]);
  return (
    <CheckboxSizeContext.Provider value={resolvedSize}>
      <BaseCheckbox.Root
        data-size={resolvedSize}
        className={mergeClassName(baseClasses, className)}
        {...props}
      />
    </CheckboxSizeContext.Provider>
  );
}

function CheckboxIndicator({ className, children, render, ...props }: CheckboxIndicatorProps) {
  const resolvedSize = useContext(CheckboxSizeContext);
  const isDefaultIcon = children === undefined && render === undefined;
  return (
    <BaseCheckbox.Indicator
      className={mergeClassName(INDICATOR_CLASSES, className)}
      render={
        isDefaultIcon
          ? (indicatorProps, state) => (
              <span {...indicatorProps}>
                {state.indeterminate ? (
                  <IndeterminateIcon size={resolvedSize} />
                ) : (
                  <CheckIcon size={resolvedSize} />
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
