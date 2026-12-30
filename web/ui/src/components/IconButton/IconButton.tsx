import { Button as BaseButton } from '@base-ui/react/button';
import { cn } from '../../lib/cn';

export type IconButtonVariant = 'ghost' | 'secondary' | 'danger';
export type IconButtonSize = 'sm' | 'md' | 'touch';

export interface IconButtonProps extends Omit<BaseButton.Props, 'aria-label'> {
  'aria-label': string;
  variant?: IconButtonVariant;
  size?: IconButtonSize;
}

const BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center rounded-lg border select-none transition-[background-color,border-color,box-shadow,color,opacity,transform] duration-150 ease-out active:translate-y-[0.5px] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[disabled]:pointer-events-none data-[disabled]:opacity-50 data-[disabled]:active:translate-y-0 motion-reduce:transition-none';

const VARIANT_CLASSES: Record<IconButtonVariant, string> = {
  ghost:
    'border-transparent bg-transparent text-ink-muted hover:bg-surface-elevated hover:text-ink active:opacity-90',
  secondary:
    'border-[var(--ae-control-secondary-border)] bg-[var(--ae-control-secondary-bg)] text-ink shadow-[var(--ae-control-secondary-shadow)] backdrop-blur-[10px] hover:border-[var(--ae-control-secondary-border-hover)] hover:bg-[var(--ae-control-secondary-bg-hover)] active:opacity-90 data-[disabled]:shadow-none',
  danger: 'border-danger/40 bg-transparent text-danger hover:bg-danger/10 active:opacity-85',
};

const SIZE_CLASSES: Record<IconButtonSize, string> = {
  sm: 'size-8',
  md: 'size-9',
  touch: 'size-12 touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

export function IconButton({
  variant = 'ghost',
  size = 'md',
  className,
  children,
  ...props
}: IconButtonProps) {
  const composedClasses = cn(BASE_CLASSES, VARIANT_CLASSES[variant], SIZE_CLASSES[size]);

  return (
    <BaseButton
      data-variant={variant}
      data-size={size}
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
