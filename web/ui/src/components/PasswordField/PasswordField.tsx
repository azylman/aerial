import { createContext, useContext } from 'react';
import { PasswordFieldPreview as BasePasswordField } from '@base-ui/react/password-field';
import { cn, mergeClassName } from '../../lib/cn';
import {
  CONTROL_TOUCH_MANIPULATION_CLASSES,
} from '../../lib/styles/buttonStyles';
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

export type PasswordFieldSize = 'sm' | 'md';

interface PasswordFieldContextValue {
  size: PasswordFieldSize;
  touchTarget: boolean;
}

const PasswordFieldContext = createContext<PasswordFieldContextValue>({
  size: 'md',
  touchTarget: false,
});

export interface PasswordFieldRootProps extends BasePasswordField.Root.Props {
  size?: PasswordFieldSize;
  touchTarget?: boolean;
}
export interface PasswordFieldGroupProps extends BasePasswordField.Group.Props {
  size?: PasswordFieldSize;
  touchTarget?: boolean;
}
export interface PasswordFieldInputProps extends Omit<BasePasswordField.Input.Props, 'size'> {
  size?: PasswordFieldSize;
  touchTarget?: boolean;
}
export interface PasswordFieldToggleProps extends BasePasswordField.Toggle.Props {
  size?: PasswordFieldSize;
  touchTarget?: boolean;
}
export type PasswordFieldToggleIndicatorProps = BasePasswordField.ToggleIndicator.Props;

const GROUP_BASE_CLASSES = cn(
  INPUT_SURFACE_CLASSES,
  INPUT_TRANSITION_CLASSES,
  INPUT_FOCUS_WITHIN_CLASSES,
  INPUT_GROUP_INVALID_CLASSES,
  INPUT_DISABLED_CLASSES,
  'flex w-full items-center rounded-md [[data-motion=reduced]_&]:transition-none',
);

const GROUP_COARSE_CLASSES = 'pointer-coarse:min-h-11';

const INPUT_BASE_CLASSES = cn(INPUT_INNER_CLASSES, 'w-full flex-1 pointer-coarse:text-base');

const INPUT_SIZE_CLASSES: Record<PasswordFieldSize, string> = {
  sm: 'px-2.5 text-xs',
  md: 'px-3 text-sm',
};

const TOGGLE_BASE_CLASSES = cn(
  INPUT_ICON_BUTTON_CLASSES,
  'rounded-r-md border border-transparent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent-ring focus-visible:ring-inset [[data-motion=reduced]_&]:transition-none',
);

const TOGGLE_COARSE_CLASSES = 'pointer-coarse:min-w-11';

const TOGGLE_SIZE_CLASSES: Record<PasswordFieldSize, string> = {
  sm: 'h-full w-8',
  md: 'h-full w-9',
};

const TOGGLE_INDICATOR_CLASSES = 'inline-flex shrink-0 items-center justify-center';

function PasswordFieldRoot({ size = 'md', touchTarget = false, ...props }: PasswordFieldRootProps) {
  return (
    <PasswordFieldContext.Provider value={{ size, touchTarget }}>
      <BasePasswordField.Root {...props} />
    </PasswordFieldContext.Provider>
  );
}

function PasswordFieldGroup({ size, touchTarget, className, ...props }: PasswordFieldGroupProps) {
  const ctx = useContext(PasswordFieldContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    GROUP_BASE_CLASSES,
    resolvedTouchTarget
      ? cn('h-12', CONTROL_TOUCH_MANIPULATION_CLASSES)
      : cn(INPUT_HEIGHT_SIZE_CLASSES[resolvedSize], GROUP_COARSE_CLASSES),
  );
  return (
    <BasePasswordField.Group
      data-size={resolvedSize}
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function PasswordFieldInput({ size, touchTarget, className, ...props }: PasswordFieldInputProps) {
  const ctx = useContext(PasswordFieldContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const baseClasses = cn(
    INPUT_BASE_CLASSES,
    INPUT_SIZE_CLASSES[resolvedSize],
    resolvedTouchTarget && cn('px-4 text-base', CONTROL_TOUCH_MANIPULATION_CLASSES),
  );
  return (
    <BasePasswordField.Input
      data-size={resolvedSize}
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function PasswordFieldToggle({
  size,
  touchTarget,
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: PasswordFieldToggleProps) {
  const ctx = useContext(PasswordFieldContext);
  const resolvedSize = size ?? ctx.size;
  const resolvedTouchTarget = touchTarget ?? ctx.touchTarget;
  const isDefaultIcon = children === undefined && render === undefined;
  const baseClasses =
    render !== undefined
      ? ''
      : cn(
          TOGGLE_BASE_CLASSES,
          resolvedTouchTarget
            ? cn('h-full self-stretch min-w-12', CONTROL_TOUCH_MANIPULATION_CLASSES)
            : cn(TOGGLE_SIZE_CLASSES[resolvedSize], TOGGLE_COARSE_CLASSES),
        );
  return (
    <BasePasswordField.Toggle
      data-size={resolvedSize}
      {...(resolvedTouchTarget ? { 'data-touch-target': 'true' } : {})}
      render={render}
      aria-label={ariaLabel ?? (isDefaultIcon ? 'Show password' : undefined)}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isDefaultIcon ? (
        <>
          <BasePasswordField.ToggleIndicator match="off" className={TOGGLE_INDICATOR_CLASSES}>
            <Icon name="eye" />
          </BasePasswordField.ToggleIndicator>
          <BasePasswordField.ToggleIndicator match="on" className={TOGGLE_INDICATOR_CLASSES}>
            <Icon name="eye-off" />
          </BasePasswordField.ToggleIndicator>
        </>
      ) : (
        children
      )}
    </BasePasswordField.Toggle>
  );
}

function PasswordFieldToggleIndicator({
  match,
  className,
  children,
  render,
  ...props
}: PasswordFieldToggleIndicatorProps) {
  const isDefaultIcon = children === undefined && render === undefined;
  return (
    <BasePasswordField.ToggleIndicator
      match={match}
      render={render}
      className={mergeClassName(TOGGLE_INDICATOR_CLASSES, className)}
      {...props}
    >
      {isDefaultIcon ? (match === 'on' ? <Icon name="eye-off" /> : <Icon name="eye" />) : children}
    </BasePasswordField.ToggleIndicator>
  );
}

export const PasswordField = {
  Root: PasswordFieldRoot,
  Group: PasswordFieldGroup,
  Input: PasswordFieldInput,
  Toggle: PasswordFieldToggle,
  ToggleIndicator: PasswordFieldToggleIndicator,
};
