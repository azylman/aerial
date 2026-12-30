import { createContext, useContext, type ComponentPropsWithRef } from 'react';
import { Field as BaseField } from '@base-ui/react/field';
import { cn } from '../../lib/cn';

export type FieldSize = 'sm' | 'md';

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
}
export interface FieldControlProps extends Omit<BaseField.Control.Props, 'size'> {
  size?: FieldSize;
}
export type FieldDescriptionProps = BaseField.Description.Props;
export type FieldErrorProps = BaseField.Error.Props;

export interface TextareaProps extends ComponentPropsWithRef<'textarea'> {
  size?: FieldSize;
}

const ROOT_CLASSES = 'flex min-w-0 flex-col gap-1.5';

const LABEL_BASE_CLASSES =
  'font-medium text-ink data-[disabled]:opacity-50 data-[invalid]:text-danger';

const LABEL_SIZE_CLASSES: Record<FieldSize, string> = {
  sm: 'text-xs',
  md: 'text-sm',
};

const CONTROL_BASE_CLASSES =
  'w-full min-w-0 rounded-lg border border-border bg-surface text-ink placeholder:text-ink-muted transition-[border-color,background-color,opacity] duration-150 ease-out hover:border-accent-border focus-visible:border-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent-ring data-[invalid]:border-danger data-[invalid]:focus-visible:ring-danger-ring aria-invalid:border-danger data-[disabled]:pointer-events-none data-[disabled]:opacity-50 disabled:pointer-events-none disabled:opacity-50 motion-reduce:transition-none';

const CONTROL_SIZE_CLASSES: Record<FieldSize, string> = {
  sm: 'h-8 px-2.5 text-xs',
  md: 'h-9 px-3 text-sm',
};

const TEXTAREA_SIZE_CLASSES: Record<FieldSize, string> = {
  sm: 'min-h-20 px-2.5 py-2 text-xs leading-5',
  md: 'min-h-24 px-3 py-2 text-sm leading-5',
};

const DESCRIPTION_CLASSES = 'text-xs leading-4 text-ink-muted';

const ERROR_CLASSES = 'text-xs font-medium leading-4 text-danger';

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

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

function FieldLabel({ size, className, ...props }: FieldLabelProps) {
  const { size: inheritedSize } = useContext(FieldContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(LABEL_BASE_CLASSES, LABEL_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseField.Label
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function FieldControl({ size, className, ...props }: FieldControlProps) {
  const { size: inheritedSize } = useContext(FieldContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(CONTROL_BASE_CLASSES, CONTROL_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseField.Control
      data-size={resolvedSize}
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

export function Textarea({
  size,
  className,
  id,
  name,
  disabled,
  value,
  defaultValue,
  required,
  readOnly,
  autoFocus,
  placeholder,
  ref,
  ...rest
}: TextareaProps) {
  const { inField, size: inheritedSize } = useContext(FieldContext);
  const resolvedSize = size ?? inheritedSize;
  const classes = cn(
    CONTROL_BASE_CLASSES,
    TEXTAREA_SIZE_CLASSES[resolvedSize],
    'resize-y',
    className,
  );

  if (inField) {
    return (
      <BaseField.Control
        id={id}
        name={name}
        disabled={disabled}
        value={value}
        defaultValue={defaultValue}
        required={required}
        readOnly={readOnly}
        autoFocus={autoFocus}
        placeholder={placeholder}
        data-size={resolvedSize}
        className={classes}
        render={<textarea {...rest} />}
        ref={ref}
      />
    );
  }

  return (
    <textarea
      ref={ref}
      id={id}
      name={name}
      disabled={disabled}
      value={value}
      defaultValue={defaultValue}
      required={required}
      readOnly={readOnly}
      autoFocus={autoFocus}
      placeholder={placeholder}
      data-size={resolvedSize}
      className={classes}
      {...rest}
    />
  );
}

export const Field = {
  Root: FieldRoot,
  Label: FieldLabel,
  Control: FieldControl,
  Description: FieldDescription,
  Error: FieldError,
};
