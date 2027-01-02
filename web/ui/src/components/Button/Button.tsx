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
  CONTROL_TOUCH_TARGET_CENTERED_CLASSES,
} from '../../lib/styles/buttonStyles';
import { Spinner } from '../Spinner/Spinner';

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger';
export type ButtonSize = 'sm' | 'md';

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
  'gap-2 rounded-full border font-medium whitespace-nowrap [[data-motion=reduced]_&]:transition-none',
);

const SPECULAR_VARIANTS = new Set<ButtonVariant>(['primary', 'secondary', 'danger']);

const VARIANT_CLASSES: Record<ButtonVariant, string> = {
  primary:
    'border-[var(--ae-control-primary-border)] bg-[var(--ae-control-primary-bg)] text-accent-fg no-underline hover:no-underline shadow-sm hover:scale-[1.025] hover:bg-[var(--ae-control-primary-bg-hover)] hover:shadow-md active:scale-[0.96] active:opacity-90 data-[disabled]:border-transparent data-[disabled]:bg-accent-solid data-[disabled]:shadow-none data-[disabled]:hover:scale-100 data-[disabled]:active:scale-100 motion-reduce:hover:scale-100 motion-reduce:active:scale-100 [[data-motion=reduced]_&]:hover:scale-100 [[data-motion=reduced]_&]:active:scale-100',
  secondary: cn(
    CONTROL_SECONDARY_SURFACE_CLASSES,
    'no-underline hover:no-underline hover:scale-[1.025] active:scale-[0.96] data-[disabled]:hover:scale-100 data-[disabled]:active:scale-100 motion-reduce:hover:scale-100 motion-reduce:active:scale-100 [[data-motion=reduced]_&]:hover:scale-100 [[data-motion=reduced]_&]:active:scale-100',
  ),
  ghost: cn(CONTROL_GHOST_CLASSES, 'no-underline hover:no-underline'),
  danger:
    'border-[var(--ae-control-danger-border)] bg-[var(--ae-control-danger-bg)] text-canvas no-underline hover:no-underline shadow-sm hover:scale-[1.025] hover:opacity-95 active:scale-[0.96] active:opacity-85 data-[disabled]:border-transparent data-[disabled]:bg-danger data-[disabled]:shadow-none data-[disabled]:hover:scale-100 data-[disabled]:active:scale-100 motion-reduce:hover:scale-100 motion-reduce:active:scale-100 [[data-motion=reduced]_&]:hover:scale-100 [[data-motion=reduced]_&]:active:scale-100',
};

const TOUCH_TARGET_CLASSES = cn(CONTROL_TOUCH_TARGET_CENTERED_CLASSES, 'after:size-full');

const SIZE_CLASSES: Record<ButtonSize, string> = {
  sm: 'h-8 px-3 text-xs',
  md: 'h-9 px-4 text-sm',
};

const ICON_ONLY_SIZE_CLASSES: Record<ButtonSize, string> = {
  sm: 'size-8 p-0',
  md: 'size-9 p-0',
};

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
      {loading ? <Spinner size="sm" /> : null}
      {children}
    </BaseButton>
  );
}
