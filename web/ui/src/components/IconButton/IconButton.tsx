import { Button as BaseButton } from '@base-ui/react/button';
import { cn } from '../../lib/cn';
import { handleSpecularPointerMove } from '../../lib/specular';

export type IconButtonVariant = 'ghost' | 'secondary' | 'danger';
export type IconButtonSize = 'xs' | 'sm' | 'md' | 'touch';

export interface IconButtonProps extends Omit<BaseButton.Props, 'aria-label'> {
  'aria-label': string;
  variant?: IconButtonVariant;
  size?: IconButtonSize;
  touchTarget?: boolean;
}

const BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center rounded-full border no-underline hover:no-underline select-none transition-[background-color,border-color,box-shadow,color,opacity,scale] duration-200 ease-[var(--ae-ease-spring)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const VARIANT_CLASSES: Record<IconButtonVariant, string> = {
  ghost:
    'border-transparent bg-transparent text-ink-muted hover:bg-surface-elevated hover:text-ink active:opacity-90',
  secondary:
    'border-[var(--ae-control-secondary-border)] bg-[var(--ae-control-secondary-bg)] text-ink shadow-[var(--ae-control-secondary-shadow)] backdrop-blur-[10px] hover:scale-[1.04] hover:border-[var(--ae-control-secondary-border-hover)] hover:bg-[var(--ae-control-secondary-bg-hover)] active:scale-[0.94] active:opacity-90 data-[disabled]:shadow-none data-[disabled]:hover:scale-100 data-[disabled]:active:scale-100 motion-reduce:hover:scale-100 motion-reduce:active:scale-100',
  danger: 'border-danger-border bg-transparent text-danger hover:bg-danger-soft active:opacity-85',
};

const SIZE_CLASSES: Record<IconButtonSize, string> = {
  xs: 'size-6',
  sm: 'size-8',
  md: 'size-9',
  touch: 'size-12 touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

const TOUCH_TARGET_CLASSES =
  "relative overflow-visible touch-manipulation [-webkit-tap-highlight-color:transparent] after:absolute after:top-1/2 after:left-1/2 after:min-h-12 after:min-w-12 after:-translate-x-1/2 after:-translate-y-1/2 after:content-['']";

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
    useSpecular && 'ae-glass-specular',
    SIZE_CLASSES[size],
    touchTarget && TOUCH_TARGET_CLASSES,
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
      className={
        typeof className === 'function'
          ? (state) => cn(composedClasses, className(state))
          : cn(composedClasses, className)
      }
      {...props}
    >
      {children}
    </BaseButton>
  );
}
