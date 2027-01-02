import {
  isValidElement,
  useCallback,
  useRef,
  useState,
  type ChangeEvent,
  type ComponentPropsWithRef,
  type ReactNode,
} from 'react';
import { cn } from '../../lib/cn';
import {
  INPUT_FOCUS_WITHIN_CLASSES,
  INPUT_SIZE_CLASSES,
  INPUT_SURFACE_CLASSES,
} from '../../lib/styles/inputStyles';
import { Button } from '../Button/Button';
import { Icon } from '../Icon/Icon';
import { Kbd } from '../Kbd/Kbd';

export type SearchInputSize = 'sm' | 'md';

export interface SearchInputProps
  extends Omit<ComponentPropsWithRef<'input'>, 'size' | 'type' | 'value' | 'defaultValue'> {
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  onClear?: () => void;
  shortcut?: ReactNode;
  size?: SearchInputSize;
  touchTarget?: boolean;
  clearLabel?: string;
  inputClassName?: string;
}

const WRAPPER_BASE_CLASSES = cn(
  INPUT_SURFACE_CLASSES,
  INPUT_FOCUS_WITHIN_CLASSES,
  'flex w-full items-center rounded-md transition-[border-color,background-color,box-shadow,opacity] ease-out has-[input:disabled]:pointer-events-none has-[input:disabled]:opacity-50 has-[input[aria-invalid=true]]:border-danger has-[input[aria-invalid=true]]:focus-within:ring-danger-ring motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none',
);

const SIZE_CLASSES: Record<SearchInputSize, string> = {
  sm: cn(INPUT_SIZE_CLASSES.sm, 'gap-1.5'),
  md: cn(INPUT_SIZE_CLASSES.md, 'gap-2'),
};

// Keep the sm clear button inside the 30px content box of h-8 (1px borders); md (34px) fits Button size="sm" (32px) natively.
const CLEAR_BUTTON_CLASSES: Record<SearchInputSize, string> = {
  sm: '-mr-1 size-6',
  md: '-mr-1.5',
};

const CLEAR_BUTTON_COARSE_POINTER_CLASSES =
  "pointer-coarse:relative pointer-coarse:overflow-visible pointer-coarse:touch-manipulation pointer-coarse:[-webkit-tap-highlight-color:transparent] pointer-coarse:after:absolute pointer-coarse:after:top-1/2 pointer-coarse:after:left-1/2 pointer-coarse:after:min-h-11 pointer-coarse:after:min-w-11 pointer-coarse:after:-translate-x-1/2 pointer-coarse:after:-translate-y-1/2 pointer-coarse:after:content-['']";

const INPUT_CLASSES =
  'h-full w-full min-w-0 flex-1 appearance-none bg-transparent text-inherit placeholder:text-ink-muted pointer-coarse:text-base focus:outline-none [&::-webkit-search-cancel-button]:hidden [&::-webkit-search-decoration]:hidden [&::-webkit-search-results-button]:hidden [&::-webkit-search-results-decoration]:hidden';

export function SearchInput({
  value,
  defaultValue,
  onValueChange,
  onClear,
  onChange,
  shortcut,
  size = 'md',
  touchTarget = false,
  clearLabel = 'Clear search',
  className,
  inputClassName,
  disabled,
  readOnly,
  ref,
  ...props
}: SearchInputProps) {
  const isControlled = value !== undefined;
  const [internalValue, setInternalValue] = useState(defaultValue ?? '');
  const currentValue = isControlled ? value : internalValue;
  const hasValue = currentValue.length > 0;
  const inputRef = useRef<HTMLInputElement | null>(null);

  const setInputRef = useCallback(
    (node: HTMLInputElement | null) => {
      inputRef.current = node;
      if (typeof ref === 'function') {
        const cleanup = ref(node);
        if (typeof cleanup === 'function') {
          return () => {
            inputRef.current = null;
            cleanup();
          };
        }
      } else if (ref) {
        ref.current = node;
      }
      return undefined;
    },
    [ref],
  );

  const handleChange = (event: ChangeEvent<HTMLInputElement>) => {
    const nextValue = event.target.value;
    if (!isControlled) {
      setInternalValue(nextValue);
    }
    onValueChange?.(nextValue);
    onChange?.(event);
  };

  const handleClear = () => {
    const input = inputRef.current;
    if (input) {
      const nativeValueSetter = Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        'value',
      )?.set;
      nativeValueSetter?.call(input, '');
      input.dispatchEvent(new Event('input', { bubbles: true }));
      input.focus();
    }
    onClear?.();
  };

  const showClear = hasValue && !disabled && !readOnly;
  const iconSize = size === 'sm' ? 14 : 16;
  const showShortcut =
    !hasValue &&
    shortcut !== undefined &&
    shortcut !== null &&
    shortcut !== '' &&
    typeof shortcut !== 'boolean';

  return (
    <div
      data-slot="search-input"
      data-size={size}
      data-touch-target={touchTarget ? 'true' : undefined}
      data-has-value={hasValue ? 'true' : undefined}
      className={cn(
        WRAPPER_BASE_CLASSES,
        SIZE_CLASSES[size],
        touchTarget && 'min-h-12 touch-manipulation [-webkit-tap-highlight-color:transparent]',
        className,
      )}
    >
      <Icon name="search" size={iconSize} className="pointer-events-none text-ink-muted" />
      <input
        {...props}
        ref={setInputRef}
        type="search"
        value={currentValue}
        onChange={handleChange}
        disabled={disabled}
        readOnly={readOnly}
        className={cn(INPUT_CLASSES, touchTarget && 'text-base', inputClassName)}
      />
      {showClear ? (
        <Button
          iconOnly
          variant="ghost"
          size="sm"
          touchTarget={touchTarget}
          aria-label={clearLabel}
          onClick={handleClear}
          className={cn(
            CLEAR_BUTTON_CLASSES[size],
            !touchTarget && CLEAR_BUTTON_COARSE_POINTER_CLASSES,
          )}
        >
          <Icon name="x" size={iconSize} />
        </Button>
      ) : showShortcut ? (
        <span className="pointer-events-none shrink-0" data-slot="shortcut">
          {isValidElement(shortcut) && shortcut.type === Kbd ? (
            shortcut
          ) : (
            <Kbd>{shortcut}</Kbd>
          )}
        </span>
      ) : null}
    </div>
  );
}
