import { createContext, useContext } from 'react';
import { PasswordFieldPreview as BasePasswordField } from '@base-ui/react/password-field';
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

export type PasswordFieldSize = 'sm' | 'md';

const PasswordFieldSizeContext = createContext<PasswordFieldSize>('md');

export interface PasswordFieldRootProps extends BasePasswordField.Root.Props {
  size?: PasswordFieldSize;
}
export interface PasswordFieldGroupProps extends BasePasswordField.Group.Props {
  size?: PasswordFieldSize;
}
export interface PasswordFieldInputProps extends Omit<BasePasswordField.Input.Props, 'size'> {
  size?: PasswordFieldSize;
}
export interface PasswordFieldToggleProps extends BasePasswordField.Toggle.Props {
  size?: PasswordFieldSize;
}
export type PasswordFieldToggleIndicatorProps = BasePasswordField.ToggleIndicator.Props;

const GROUP_BASE_CLASSES = cn(
  INPUT_SURFACE_CLASSES,
  INPUT_TRANSITION_CLASSES,
  INPUT_FOCUS_WITHIN_CLASSES,
  INPUT_GROUP_INVALID_CLASSES,
  INPUT_DISABLED_CLASSES,
  'flex w-full items-center rounded-md',
);

const INPUT_BASE_CLASSES = cn(INPUT_INNER_CLASSES, 'w-full flex-1');

const INPUT_SIZE_CLASSES: Record<PasswordFieldSize, string> = {
  sm: 'px-2.5 text-xs',
  md: 'px-3 text-sm',
};

const TOGGLE_BASE_CLASSES = cn(
  INPUT_ICON_BUTTON_CLASSES,
  'rounded-r-md border border-transparent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent-ring focus-visible:ring-inset',
);

const TOGGLE_SIZE_CLASSES: Record<PasswordFieldSize, string> = {
  sm: 'h-full w-8',
  md: 'h-full w-9',
};

const TOGGLE_INDICATOR_CLASSES = 'inline-flex shrink-0 items-center justify-center';

function PasswordFieldRoot({ size = 'md', ...props }: PasswordFieldRootProps) {
  return (
    <PasswordFieldSizeContext.Provider value={size}>
      <BasePasswordField.Root {...props} />
    </PasswordFieldSizeContext.Provider>
  );
}

function PasswordFieldGroup({ size, className, ...props }: PasswordFieldGroupProps) {
  const inheritedSize = useContext(PasswordFieldSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(GROUP_BASE_CLASSES, INPUT_HEIGHT_SIZE_CLASSES[resolvedSize]);
  return (
    <BasePasswordField.Group
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function PasswordFieldInput({ size, className, ...props }: PasswordFieldInputProps) {
  const inheritedSize = useContext(PasswordFieldSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(INPUT_BASE_CLASSES, INPUT_SIZE_CLASSES[resolvedSize]);
  return (
    <BasePasswordField.Input
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function PasswordFieldToggle({
  size,
  className,
  children,
  render,
  'aria-label': ariaLabel,
  ...props
}: PasswordFieldToggleProps) {
  const inheritedSize = useContext(PasswordFieldSizeContext);
  const resolvedSize = size ?? inheritedSize;
  const isDefaultIcon = children === undefined && render === undefined;
  const baseClasses = render !== undefined ? '' : cn(TOGGLE_BASE_CLASSES, TOGGLE_SIZE_CLASSES[resolvedSize]);
  return (
    <BasePasswordField.Toggle
      data-size={resolvedSize}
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
