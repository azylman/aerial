import { Button as BaseButton } from '@base-ui/react/button';
import { cn } from '../../lib/cn';
import { handleSpecularPointerMove } from '../../lib/specular';

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger' | 'link';
export type ButtonSize = 'xs' | 'sm' | 'md' | 'touch';

export interface ButtonProps extends BaseButton.Props {
  variant?: ButtonVariant;
  size?: ButtonSize;
  loading?: boolean;
  touchTarget?: boolean;
}

const BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center gap-2 rounded-full border font-medium whitespace-nowrap select-none transition-[background-color,border-color,box-shadow,color,opacity,scale] duration-200 ease-[var(--ae-ease-spring)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const SPECULAR_VARIANTS = new Set<ButtonVariant>(['primary', 'secondary', 'danger']);

const VARIANT_CLASSES: Record<ButtonVariant, string> = {
  primary:
    'border-[var(--ae-control-primary-border)] bg-[var(--ae-control-primary-bg)] text-[var(--ae-accent-fg)] no-underline hover:no-underline shadow-[var(--ae-control-primary-shadow)] hover:scale-[1.025] hover:bg-[var(--ae-control-primary-bg-hover)] hover:shadow-[var(--ae-control-primary-shadow-hover)] active:scale-[0.96] active:opacity-90 data-[disabled]:border-transparent data-[disabled]:bg-[var(--ae-accent-solid)] data-[disabled]:shadow-none data-[disabled]:hover:scale-100 data-[disabled]:active:scale-100 motion-reduce:hover:scale-100 motion-reduce:active:scale-100',
  secondary:
    'border-[var(--ae-control-secondary-border)] bg-[var(--ae-control-secondary-bg)] text-ink no-underline hover:no-underline shadow-[var(--ae-control-secondary-shadow)] backdrop-blur-[10px] hover:scale-[1.025] hover:border-[var(--ae-control-secondary-border-hover)] hover:bg-[var(--ae-control-secondary-bg-hover)] active:scale-[0.96] active:opacity-90 data-[disabled]:shadow-none data-[disabled]:hover:scale-100 data-[disabled]:active:scale-100 motion-reduce:hover:scale-100 motion-reduce:active:scale-100',
  ghost:
    'border-transparent bg-transparent text-ink-muted no-underline hover:no-underline hover:bg-surface-elevated hover:text-ink active:opacity-90',
  danger:
    'border-[var(--ae-control-danger-border)] bg-[var(--ae-control-danger-bg)] text-canvas no-underline hover:no-underline shadow-[var(--ae-control-danger-shadow)] hover:scale-[1.025] hover:opacity-95 active:scale-[0.96] active:opacity-85 data-[disabled]:border-transparent data-[disabled]:bg-danger data-[disabled]:shadow-none data-[disabled]:hover:scale-100 data-[disabled]:active:scale-100 motion-reduce:hover:scale-100 motion-reduce:active:scale-100',
  link: 'h-auto rounded-sm border-transparent bg-transparent px-0 text-accent underline underline-offset-4 hover:opacity-80 active:opacity-70',
};

const TOUCH_TARGET_CLASSES =
  "relative overflow-visible touch-manipulation [-webkit-tap-highlight-color:transparent] after:absolute after:top-1/2 after:left-1/2 after:size-full after:min-h-12 after:min-w-12 after:-translate-x-1/2 after:-translate-y-1/2 after:content-['']";

const SIZE_CLASSES: Record<ButtonSize, string> = {
  xs: 'h-7 px-2.5 text-xs',
  sm: 'h-8 px-3 text-xs',
  md: 'h-9 px-4 text-sm',
  touch: 'h-12 px-5 text-base touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

const SPINNER_SIZE_CLASSES: Record<ButtonSize, string> = {
  xs: 'size-3',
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
  touchTarget = false,
  disabled = false,
  focusableWhenDisabled,
  className,
  onPointerMove,
  children,
  ...props
}: ButtonProps) {
  const isDisabled = disabled || loading;
  const isFocusableWhenDisabled = focusableWhenDisabled ?? loading;
  const useSpecular = SPECULAR_VARIANTS.has(variant) && !touchTarget;
  const composedClasses = cn(
    BASE_CLASSES,
    SIZE_CLASSES[size],
    VARIANT_CLASSES[variant],
    useSpecular && 'ae-glass-specular',
    touchTarget && TOUCH_TARGET_CLASSES,
  );
  const trackSpecular = useSpecular && !isDisabled;

  return (
    <BaseButton
      disabled={isDisabled}
      focusableWhenDisabled={isFocusableWhenDisabled}
      aria-busy={loading ? true : undefined}
      data-variant={variant}
      data-size={size}
      data-loading={loading ? 'true' : undefined}
      data-touch-target={touchTarget ? 'true' : undefined}
      onPointerMove={(event) => {
        if (trackSpecular) {
          handleSpecularPointerMove(event);
        }
        onPointerMove?.(event);
      }}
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
