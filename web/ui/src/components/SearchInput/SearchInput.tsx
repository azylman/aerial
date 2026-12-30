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
import { IconButton } from '../IconButton/IconButton';
import { Kbd } from '../Kbd/Kbd';

export type SearchInputShape = 'default' | 'pill';
export type SearchInputSize = 'sm' | 'md' | 'touch';

export interface SearchInputProps
  extends Omit<ComponentPropsWithRef<'input'>, 'size' | 'type' | 'value' | 'defaultValue'> {
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  onClear?: () => void;
  shortcut?: ReactNode;
  shape?: SearchInputShape;
  size?: SearchInputSize;
  clearLabel?: string;
  inputClassName?: string;
}

const WRAPPER_BASE_CLASSES =
  'flex w-full min-w-0 items-center border border-border bg-surface text-ink transition-[border-color,background-color,box-shadow,opacity] duration-150 ease-out hover:border-accent-border focus-within:border-accent focus-within:ring-2 focus-within:ring-accent-ring has-[input:disabled]:pointer-events-none has-[input:disabled]:opacity-50 has-[input[aria-invalid=true]]:border-danger has-[input[aria-invalid=true]]:focus-within:ring-danger-ring motion-reduce:transition-none';

const SHAPE_CLASSES: Record<SearchInputShape, string> = {
  default: 'rounded-lg',
  pill: 'rounded-full',
};

const SIZE_CLASSES: Record<SearchInputSize, string> = {
  sm: 'h-8 gap-1.5 px-2.5 text-xs',
  md: 'h-9 gap-2 px-3 text-sm',
  touch: 'h-12 gap-2.5 px-4 text-base touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

const ICON_SIZE_CLASSES: Record<SearchInputSize, string> = {
  sm: 'size-3.5',
  md: 'size-4',
  touch: 'size-5',
};

const CLEAR_BUTTON_CLASSES: Record<SearchInputSize, string> = {
  sm: '-mr-1 size-6',
  md: '-mr-1.5 size-7',
  touch: '-mr-2 size-9',
};

const INPUT_CLASSES =
  'h-full w-full min-w-0 flex-1 appearance-none bg-transparent text-inherit placeholder:text-ink-muted focus:outline-none [&::-webkit-search-cancel-button]:hidden [&::-webkit-search-decoration]:hidden [&::-webkit-search-results-button]:hidden [&::-webkit-search-results-decoration]:hidden';

function SearchIcon({ size }: { size: SearchInputSize }) {
  return (
    <svg
      aria-hidden="true"
      className={cn('pointer-events-none shrink-0 text-ink-muted', ICON_SIZE_CLASSES[size])}
      viewBox="0 0 24 24"
      fill="none"
    >
      <circle cx="11" cy="11" r="7" stroke="currentColor" strokeWidth="1.75" />
      <path d="m20 20-3.5-3.5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
    </svg>
  );
}

function ClearIcon({ size }: { size: SearchInputSize }) {
  return (
    <svg
      aria-hidden="true"
      className={cn('shrink-0', ICON_SIZE_CLASSES[size])}
      viewBox="0 0 24 24"
      fill="none"
    >
      <path
        d="m18 6-12 12M6 6l12 12"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

export function SearchInput({
  value,
  defaultValue,
  onValueChange,
  onClear,
  onChange,
  shortcut,
  shape = 'default',
  size = 'md',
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
  const showShortcut =
    !hasValue &&
    shortcut !== undefined &&
    shortcut !== null &&
    shortcut !== '' &&
    typeof shortcut !== 'boolean';

  return (
    <div
      data-slot="search-input"
      data-shape={shape}
      data-size={size}
      data-has-value={hasValue ? 'true' : undefined}
      className={cn(WRAPPER_BASE_CLASSES, SHAPE_CLASSES[shape], SIZE_CLASSES[size], className)}
    >
      <SearchIcon size={size} />
      <input
        {...props}
        ref={setInputRef}
        type="search"
        value={currentValue}
        onChange={handleChange}
        disabled={disabled}
        readOnly={readOnly}
        className={cn(INPUT_CLASSES, inputClassName)}
      />
      {showClear ? (
        <IconButton
          variant="ghost"
          size="sm"
          aria-label={clearLabel}
          onClick={handleClear}
          className={CLEAR_BUTTON_CLASSES[size]}
        >
          <ClearIcon size={size} />
        </IconButton>
      ) : showShortcut ? (
        <span className="pointer-events-none shrink-0" data-slot="shortcut">
          {isValidElement(shortcut) && shortcut.type === Kbd ? (
            shortcut
          ) : (
            <Kbd size={size === 'sm' ? 'sm' : 'md'}>{shortcut}</Kbd>
          )}
        </span>
      ) : null}
    </div>
  );
}
