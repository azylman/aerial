import { createContext, isValidElement, useContext } from 'react';
import { Field as BaseField } from '@base-ui/react/field';
import { cn, mergeClassName } from '../../lib/cn';
import {
  INPUT_DISABLED_CLASSES,
  INPUT_FOCUS_VISIBLE_CLASSES,
  INPUT_INVALID_CLASSES,
  INPUT_NATIVE_DISABLED_CLASSES,
  INPUT_SIZE_CLASSES,
  INPUT_SURFACE_CLASSES,
  INPUT_TRANSITION_CLASSES,
} from '../../lib/styles/inputStyles';

export type FieldSize = 'sm' | 'md';
export type FieldLabelVariant = 'default' | 'option';

interface FieldContextValue {
  inField: boolean;
  size: FieldSize;
}

const FieldContext = createContext<FieldContextValue>({ inField: false, size: 'md' });

export interface FieldRootProps extends BaseField.Root.Props {
  size?: FieldSize;
}
export interface FieldLabelProps extends BaseField.Label.Props {
  size?: FieldSize;
  variant?: FieldLabelVariant;
}
export interface FieldControlProps extends Omit<BaseField.Control.Props, 'size'> {
  size?: FieldSize;
}
export type FieldDescriptionProps = BaseField.Description.Props;
export type FieldErrorProps = BaseField.Error.Props;

const ROOT_CLASSES = 'flex min-w-0 flex-col gap-1.5';

const LABEL_BASE_CLASSES =
  'font-medium text-ink data-[disabled]:opacity-50 data-[invalid]:text-danger';

const LABEL_SIZE_CLASSES: Record<FieldSize, string> = {
  sm: 'text-xs',
  md: 'text-sm',
};

const LABEL_OPTION_CLASSES =
  'flex w-full min-w-0 cursor-pointer flex-row items-center justify-between gap-3 border-l-2 border-transparent px-3 py-3 transition-[background-color,border-color] ease-out hover:bg-canvas data-[selected]:border-accent data-[selected]:bg-accent-soft motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const CONTROL_BASE_CLASSES = cn(
  INPUT_SURFACE_CLASSES,
  INPUT_TRANSITION_CLASSES,
  INPUT_FOCUS_VISIBLE_CLASSES,
  INPUT_INVALID_CLASSES,
  INPUT_DISABLED_CLASSES,
  INPUT_NATIVE_DISABLED_CLASSES,
  'w-full rounded-md placeholder:text-ink-muted aria-invalid:border-danger',
);

const TEXTAREA_SIZE_CLASSES: Record<FieldSize, string> = {
  sm: 'min-h-20 px-2.5 py-2 text-xs leading-5',
  md: 'min-h-24 px-3 py-2 text-sm leading-5',
};

const DESCRIPTION_CLASSES = 'text-xs leading-4 text-ink-muted';

const ERROR_CLASSES = 'text-xs font-medium leading-4 text-danger';

function FieldRoot({ size = 'md', className, ...props }: FieldRootProps) {
  return (
    <FieldContext.Provider value={{ inField: true, size }}>
      <BaseField.Root
        data-size={size}
        className={mergeClassName(ROOT_CLASSES, className)}
        {...props}
      />
    </FieldContext.Provider>
  );
}

function FieldLabel({ size, variant = 'default', className, ...props }: FieldLabelProps) {
  const { size: inheritedSize } = useContext(FieldContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(
    LABEL_BASE_CLASSES,
    LABEL_SIZE_CLASSES[resolvedSize],
    variant === 'option' && LABEL_OPTION_CLASSES,
  );
  return (
    <BaseField.Label
      data-size={resolvedSize}
      data-variant={variant !== 'default' ? variant : undefined}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function FieldControl({ size, className, render, ...props }: FieldControlProps) {
  const { size: inheritedSize } = useContext(FieldContext);
  const resolvedSize = size ?? inheritedSize;
  const isTextarea = isValidElement(render) && render.type === 'textarea';
  const baseClasses = isTextarea
    ? cn(CONTROL_BASE_CLASSES, TEXTAREA_SIZE_CLASSES[resolvedSize], 'resize-y')
    : cn(CONTROL_BASE_CLASSES, INPUT_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseField.Control
      data-size={resolvedSize}
      render={render}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function FieldDescription({ className, ...props }: FieldDescriptionProps) {
  return (
    <BaseField.Description className={mergeClassName(DESCRIPTION_CLASSES, className)} {...props} />
  );
}

function FieldError({ className, ...props }: FieldErrorProps) {
  return <BaseField.Error className={mergeClassName(ERROR_CLASSES, className)} {...props} />;
}

export const Field = {
  Root: FieldRoot,
  Label: FieldLabel,
  Control: FieldControl,
  Description: FieldDescription,
  Error: FieldError,
};
