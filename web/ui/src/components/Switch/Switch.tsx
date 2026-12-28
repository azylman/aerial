import type { ReactNode } from 'react';
import { Switch as BaseSwitch } from '@base-ui/react/switch';
import { cn } from '../../lib/cn';

export type SwitchSize = 'sm' | 'md' | 'touch';

export interface SwitchProps extends Omit<BaseSwitch.Root.Props, 'children'> {
  size?: SwitchSize;
  label?: ReactNode;
}

const ROOT_BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center rounded-full border border-border bg-surface-elevated p-0.5 transition-[background-color,border-color,opacity] duration-150 ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[checked]:border-transparent data-[checked]:bg-accent data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const ROOT_SIZE_CLASSES: Record<SwitchSize, string> = {
  sm: 'h-5 w-9',
  md: 'h-6 w-11',
  touch:
    "relative h-8 w-14 touch-manipulation [-webkit-tap-highlight-color:transparent] before:absolute before:inset-x-0 before:-inset-y-[9px] before:content-['']",
};

const THUMB_BASE_CLASSES =
  'pointer-events-none block rounded-full bg-ink shadow-xs transition-transform duration-150 ease-out data-[checked]:bg-canvas motion-reduce:transition-none';

const THUMB_SIZE_CLASSES: Record<SwitchSize, string> = {
  sm: 'size-3.5 data-[checked]:translate-x-4',
  md: 'size-4.5 data-[checked]:translate-x-5',
  touch: 'size-6.5 data-[checked]:translate-x-6',
};

const LABEL_SIZE_CLASSES: Record<SwitchSize, string> = {
  sm: 'text-xs',
  md: 'text-sm',
  touch: 'text-base',
};

export function Switch({
  size = 'md',
  label,
  className,
  disabled,
  ...props
}: SwitchProps) {
  const rootClasses = cn(ROOT_BASE_CLASSES, ROOT_SIZE_CLASSES[size]);
  const switchControl = (
    <BaseSwitch.Root
      data-size={size}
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
        size === 'touch'
          ? 'min-h-12 touch-manipulation [-webkit-tap-highlight-color:transparent]'
          : undefined,
      )}
    >
      {switchControl}
      <span className={cn('font-medium', LABEL_SIZE_CLASSES[size], disabled ? 'opacity-50' : undefined)}>
        {label}
      </span>
    </label>
  );
}
