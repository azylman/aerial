import { Button as BaseButton } from '@base-ui/react/button';
import { cn } from '../../lib/cn';

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger';
export type ButtonSize = 'sm' | 'md' | 'touch';

export interface ButtonProps extends BaseButton.Props {
  variant?: ButtonVariant;
  size?: ButtonSize;
  loading?: boolean;
}

const BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center gap-2 rounded-lg border font-medium whitespace-nowrap select-none transition-[background-color,border-color,color,opacity] duration-150 ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const VARIANT_CLASSES: Record<ButtonVariant, string> = {
  primary:
    'border-black/10 bg-[var(--ae-accent-solid)] text-[var(--ae-accent-fg)] hover:bg-[var(--ae-accent-solid-hover)] active:opacity-90 dark:border-white/15',
  secondary:
    'border-border bg-surface-elevated text-ink hover:border-accent/50 hover:bg-surface active:opacity-90',
  ghost:
    'border-transparent bg-transparent text-ink-muted hover:bg-surface-elevated hover:text-ink active:opacity-90',
  danger: 'border-transparent bg-danger text-canvas hover:opacity-90 active:opacity-85',
};

const SIZE_CLASSES: Record<ButtonSize, string> = {
  sm: 'h-8 px-3 text-xs',
  md: 'h-9 px-4 text-sm',
  touch: 'h-12 px-5 text-base touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

const SPINNER_SIZE_CLASSES: Record<ButtonSize, string> = {
  sm: 'size-3.5',
  md: 'size-4',
  touch: 'size-4.5',
};

function LoadingSpinner({ size }: { size: ButtonSize }) {
  return (
    <svg
      aria-hidden="true"
      className={cn('shrink-0 animate-spin motion-reduce:animate-none', SPINNER_SIZE_CLASSES[size])}
      viewBox="0 0 24 24"
      fill="none"
    >
      <circle
        className="opacity-25"
        cx="12"
        cy="12"
        r="10"
        stroke="currentColor"
        strokeWidth="3"
      />
      <path
        className="opacity-90"
        fill="currentColor"
        d="M12 2a10 10 0 0 1 10 10h-3a7 7 0 0 0-7-7V2Z"
      />
    </svg>
  );
}

export function Button({
  variant = 'primary',
  size = 'md',
  loading = false,
  disabled = false,
  focusableWhenDisabled,
  className,
  children,
  ...props
}: ButtonProps) {
  const isDisabled = disabled || loading;
  const isFocusableWhenDisabled = focusableWhenDisabled ?? loading;
  const composedClasses = cn(BASE_CLASSES, VARIANT_CLASSES[variant], SIZE_CLASSES[size]);

  return (
    <BaseButton
      disabled={isDisabled}
      focusableWhenDisabled={isFocusableWhenDisabled}
      aria-busy={loading ? true : undefined}
      data-variant={variant}
      data-size={size}
      data-loading={loading ? 'true' : undefined}
      className={
        typeof className === 'function'
          ? (state) => cn(composedClasses, className(state))
          : cn(composedClasses, className)
      }
      {...props}
    >
      {loading ? <LoadingSpinner size={size} /> : null}
      {children}
    </BaseButton>
  );
}
