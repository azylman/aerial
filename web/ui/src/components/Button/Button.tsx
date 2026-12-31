import { Button as BaseButton } from '@base-ui/react/button';
import { cn, mergeClassName } from '../../lib/cn';
import { handleSpecularPointerMove } from '../../lib/specular';
import {
  CONTROL_FOCUS_RING_CLASSES,
  CONTROL_GHOST_CLASSES,
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_SECONDARY_SURFACE_CLASSES,
  CONTROL_SPECULAR_CLASS,
  CONTROL_SPRING_TRANSITION_CLASSES,
  CONTROL_TOUCH_MANIPULATION_CLASSES,
  CONTROL_TOUCH_TARGET_CENTERED_CLASSES,
} from '../../lib/styles/buttonStyles';

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger' | 'link';
export type ButtonSize = 'xs' | 'sm' | 'md' | 'touch';

export interface ButtonProps extends BaseButton.Props {
  variant?: ButtonVariant;
  size?: ButtonSize;
  loading?: boolean;
  touchTarget?: boolean;
  iconOnly?: boolean;
}

const BASE_CLASSES = cn(
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_SPRING_TRANSITION_CLASSES,
  CONTROL_FOCUS_RING_CLASSES,
  'gap-2 rounded-full border font-medium whitespace-nowrap',
);

const SPECULAR_VARIANTS = new Set<ButtonVariant>(['primary', 'secondary', 'danger']);

const VARIANT_CLASSES: Record<ButtonVariant, string> = {
  primary:
    'border-[var(--ae-control-primary-border)] bg-[var(--ae-control-primary-bg)] text-[var(--ae-accent-fg)] no-underline hover:no-underline shadow-[var(--ae-control-primary-shadow)] hover:scale-[1.025] hover:bg-[var(--ae-control-primary-bg-hover)] hover:shadow-[var(--ae-control-primary-shadow-hover)] active:scale-[0.96] active:opacity-90 data-[disabled]:border-transparent data-[disabled]:bg-[var(--ae-accent-solid)] data-[disabled]:shadow-none data-[disabled]:hover:scale-100 data-[disabled]:active:scale-100 motion-reduce:hover:scale-100 motion-reduce:active:scale-100',
  secondary: cn(
    CONTROL_SECONDARY_SURFACE_CLASSES,
    'no-underline hover:no-underline hover:scale-[1.025] active:scale-[0.96]',
  ),
  ghost: cn(CONTROL_GHOST_CLASSES, 'no-underline hover:no-underline'),
  danger:
    'border-[var(--ae-control-danger-border)] bg-[var(--ae-control-danger-bg)] text-canvas no-underline hover:no-underline shadow-[var(--ae-control-danger-shadow)] hover:scale-[1.025] hover:opacity-95 active:scale-[0.96] active:opacity-85 data-[disabled]:border-transparent data-[disabled]:bg-danger data-[disabled]:shadow-none data-[disabled]:hover:scale-100 data-[disabled]:active:scale-100 motion-reduce:hover:scale-100 motion-reduce:active:scale-100',
  link: 'h-auto rounded-sm border-transparent bg-transparent px-0 text-accent underline underline-offset-4 hover:opacity-80 active:opacity-70',
};

const TOUCH_TARGET_CLASSES = cn(CONTROL_TOUCH_TARGET_CENTERED_CLASSES, 'after:size-full');

const SIZE_CLASSES: Record<ButtonSize, string> = {
  xs: 'h-7 px-2.5 text-xs',
  sm: 'h-8 px-3 text-xs',
  md: 'h-9 px-4 text-sm',
  touch: cn('h-12 px-5 text-base', CONTROL_TOUCH_MANIPULATION_CLASSES),
};

const ICON_ONLY_SIZE_CLASSES: Record<ButtonSize, string> = {
  xs: 'size-6 p-0',
  sm: 'size-8 p-0',
  md: 'size-9 p-0',
  touch: cn('size-12 p-0', CONTROL_TOUCH_MANIPULATION_CLASSES),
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
  iconOnly = false,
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
    iconOnly ? ICON_ONLY_SIZE_CLASSES[size] : SIZE_CLASSES[size],
    VARIANT_CLASSES[variant],
    useSpecular && CONTROL_SPECULAR_CLASS,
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
      data-icon-only={iconOnly ? 'true' : undefined}
      onPointerMove={(event) => {
        if (trackSpecular) {
          handleSpecularPointerMove(event);
        }
        onPointerMove?.(event);
      }}
      className={mergeClassName(composedClasses, className)}
      {...props}
    >
      {loading ? <LoadingSpinner size={size} /> : null}
      {children}
    </BaseButton>
  );
}
