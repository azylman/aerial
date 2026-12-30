import { createContext, useContext } from 'react';
import { PasswordFieldPreview as BasePasswordField } from '@base-ui/react/password-field';
import { cn } from '../../lib/cn';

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

const GROUP_BASE_CLASSES =
  'flex w-full min-w-0 items-center rounded-lg border border-border bg-surface text-ink transition-[border-color,background-color,opacity] duration-150 ease-out hover:border-accent-border focus-within:border-accent focus-within:ring-2 focus-within:ring-accent-ring data-[invalid]:border-danger data-[invalid]:focus-within:ring-danger-ring data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const GROUP_SIZE_CLASSES: Record<PasswordFieldSize, string> = {
  sm: 'h-8 text-xs',
  md: 'h-9 text-sm',
};

const INPUT_BASE_CLASSES =
  'h-full w-full min-w-0 flex-1 bg-transparent text-ink placeholder:text-ink-muted outline-none disabled:pointer-events-none disabled:opacity-50';

const INPUT_SIZE_CLASSES: Record<PasswordFieldSize, string> = {
  sm: 'px-2.5 text-xs',
  md: 'px-3 text-sm',
};

const TOGGLE_BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center rounded-r-lg border border-transparent bg-transparent text-ink-muted transition-[background-color,color,opacity] duration-150 ease-out hover:bg-surface-elevated hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const TOGGLE_SIZE_CLASSES: Record<PasswordFieldSize, string> = {
  sm: 'h-full w-8',
  md: 'h-full w-9',
};

const TOGGLE_INDICATOR_CLASSES = 'inline-flex shrink-0 items-center justify-center';

function EyeIcon() {
  return (
    <svg aria-hidden="true" className="size-4 shrink-0" viewBox="0 0 24 24" fill="none">
      <path
        d="M2.25 12s3.75-6.75 9.75-6.75S21.75 12 21.75 12s-3.75 6.75-9.75 6.75S2.25 12 2.25 12Z"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <circle cx="12" cy="12" r="3" stroke="currentColor" strokeWidth="1.75" />
    </svg>
  );
}

function EyeOffIcon() {
  return (
    <svg aria-hidden="true" className="size-4 shrink-0" viewBox="0 0 24 24" fill="none">
      <path
        d="M3 3l18 18M10.58 10.58a2 2 0 0 0 2.83 2.83M9.88 5.09A9.77 9.77 0 0 1 12 4.88c6 0 9.75 7.12 9.75 7.12a16.82 16.82 0 0 1-3.11 4.19M6.23 6.23A16.88 16.88 0 0 0 2.25 12S6 19.12 12 19.12a9.64 9.64 0 0 0 4.35-1.02"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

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
  const baseClasses = cn(GROUP_BASE_CLASSES, GROUP_SIZE_CLASSES[resolvedSize]);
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
            <EyeIcon />
          </BasePasswordField.ToggleIndicator>
          <BasePasswordField.ToggleIndicator match="on" className={TOGGLE_INDICATOR_CLASSES}>
            <EyeOffIcon />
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
      {isDefaultIcon ? (match === 'on' ? <EyeOffIcon /> : <EyeIcon />) : children}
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
