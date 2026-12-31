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

export type IconButtonVariant = 'ghost' | 'secondary' | 'danger';
export type IconButtonSize = 'xs' | 'sm' | 'md' | 'touch';

export interface IconButtonProps extends Omit<BaseButton.Props, 'aria-label'> {
  'aria-label': string;
  variant?: IconButtonVariant;
  size?: IconButtonSize;
  touchTarget?: boolean;
}

const BASE_CLASSES = cn(
  CONTROL_INTERACTIVE_BASE_CLASSES,
  CONTROL_SPRING_TRANSITION_CLASSES,
  CONTROL_FOCUS_RING_CLASSES,
  'rounded-full border no-underline hover:no-underline',
);

const VARIANT_CLASSES: Record<IconButtonVariant, string> = {
  ghost: CONTROL_GHOST_CLASSES,
  secondary: cn(CONTROL_SECONDARY_SURFACE_CLASSES, 'hover:scale-[1.04] active:scale-[0.94]'),
  danger: 'border-danger-border bg-transparent text-danger hover:bg-danger-soft active:opacity-85',
};

const SIZE_CLASSES: Record<IconButtonSize, string> = {
  xs: 'size-6',
  sm: 'size-8',
  md: 'size-9',
  touch: cn('size-12', CONTROL_TOUCH_MANIPULATION_CLASSES),
};

export function IconButton({
  variant = 'ghost',
  size = 'md',
  touchTarget = false,
  className,
  onPointerMove,
  children,
  ...props
}: IconButtonProps) {
  const useSpecular = variant === 'secondary' && !touchTarget;
  const composedClasses = cn(
    BASE_CLASSES,
    VARIANT_CLASSES[variant],
    useSpecular && CONTROL_SPECULAR_CLASS,
    SIZE_CLASSES[size],
    touchTarget && CONTROL_TOUCH_TARGET_CENTERED_CLASSES,
  );

  return (
    <BaseButton
      data-variant={variant}
      data-size={size}
      data-touch-target={touchTarget ? 'true' : undefined}
      onPointerMove={(event) => {
        if (useSpecular && !props.disabled) {
          handleSpecularPointerMove(event);
        }
        onPointerMove?.(event);
      }}
      className={mergeClassName(composedClasses, className)}
      {...props}
    >
      {children}
    </BaseButton>
  );
}
