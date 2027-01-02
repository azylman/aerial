import type { ReactNode } from 'react';
import { Switch as BaseSwitch } from '@base-ui/react/switch';
import { cn } from '../../lib/cn';
import { CONTROL_TOUCH_TARGET_BASE_CLASSES } from '../../lib/styles/buttonStyles';

export type SwitchSize = 'sm' | 'md';

export interface SwitchProps extends Omit<BaseSwitch.Root.Props, 'children'> {
  size?: SwitchSize;
  touchTarget?: boolean;
  label?: ReactNode;
}

const ROOT_BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center rounded-full border border-[var(--ae-control-switch-border)] bg-[var(--ae-control-switch-bg)] p-0.5 transition-[background-color,border-color,box-shadow,opacity] ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[checked]:border-[var(--ae-control-switch-checked-border)] data-[checked]:bg-[var(--ae-control-switch-checked-bg)] data-[checked]:shadow-sm data-[disabled]:pointer-events-none data-[disabled]:opacity-50 data-[disabled]:shadow-none motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const ROOT_SIZE_CLASSES: Record<SwitchSize, string> = {
  sm: 'h-5 w-9',
  md: 'h-6 w-11',
};

const TOUCH_TARGET_CLASSES = cn(
  CONTROL_TOUCH_TARGET_BASE_CLASSES,
  'after:top-1/2 after:left-1/2 after:min-h-12 after:min-w-12 after:-translate-x-1/2 after:-translate-y-1/2',
);

const COARSE_TOUCH_TARGET_CLASSES =
  "pointer-coarse:relative pointer-coarse:touch-manipulation pointer-coarse:[-webkit-tap-highlight-color:transparent] pointer-coarse:after:absolute pointer-coarse:after:top-1/2 pointer-coarse:after:left-1/2 pointer-coarse:after:min-h-11 pointer-coarse:after:min-w-11 pointer-coarse:after:-translate-x-1/2 pointer-coarse:after:-translate-y-1/2 pointer-coarse:after:content-['']";

const THUMB_BASE_CLASSES =
  'pointer-events-none block rounded-full bg-[var(--ae-control-thumb-bg)] data-[checked]:bg-[var(--ae-control-thumb-checked-bg)] shadow-sm transition-[translate,box-shadow] ease-spring motion-reduce:transition-none [[data-motion=reduced]_&]:transition-none';

const THUMB_SIZE_CLASSES: Record<SwitchSize, string> = {
  sm: 'size-3.5 data-[checked]:translate-x-4',
  md: 'size-4.5 data-[checked]:translate-x-5',
};

const LABEL_SIZE_CLASSES: Record<SwitchSize, string> = {
  sm: 'text-xs',
  md: 'text-sm',
};

export function Switch({
  size = 'md',
  touchTarget = false,
  label,
  className,
  disabled,
  ...props
}: SwitchProps) {
  const rootClasses = cn(
    ROOT_BASE_CLASSES,
    ROOT_SIZE_CLASSES[size],
    label === undefined && (touchTarget ? TOUCH_TARGET_CLASSES : COARSE_TOUCH_TARGET_CLASSES),
  );
  const switchControl = (
    <BaseSwitch.Root
      data-size={size}
      data-touch-target={touchTarget ? 'true' : undefined}
      disabled={disabled}
      className={
        typeof className === 'function'
          ? (state) => cn(rootClasses, className(state))
          : cn(rootClasses, className)
      }
      {...props}
    >
      <BaseSwitch.Thumb className={cn(THUMB_BASE_CLASSES, THUMB_SIZE_CLASSES[size])} />
    </BaseSwitch.Root>
  );

  if (label === undefined) {
    return switchControl;
  }

  return (
    <label
      data-disabled={disabled ? '' : undefined}
      className={cn(
        'inline-flex cursor-pointer items-center gap-2.5 select-none text-ink data-[disabled]:cursor-not-allowed',
        touchTarget
          ? 'min-h-12 touch-manipulation [-webkit-tap-highlight-color:transparent]'
          : 'pointer-coarse:min-h-11 pointer-coarse:touch-manipulation pointer-coarse:[-webkit-tap-highlight-color:transparent]',
      )}
    >
      {switchControl}
      <span className={cn('font-medium', LABEL_SIZE_CLASSES[size], disabled ? 'opacity-50' : undefined)}>
        {label}
      </span>
    </label>
  );
}
