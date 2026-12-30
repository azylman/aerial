import { createContext, useContext } from 'react';
import { Toggle as BaseToggle } from '@base-ui/react/toggle';
import { ToggleGroup as BaseToggleGroup } from '@base-ui/react/toggle-group';
import { cn } from '../../lib/cn';

export type ToggleVariant = 'pill' | 'segmented' | 'segmented-pill';
export type ToggleSize = 'sm' | 'md' | 'touch';

interface ToggleGroupContextValue {
  variant: ToggleVariant;
  size: ToggleSize;
}

const ToggleGroupContext = createContext<ToggleGroupContextValue | null>(null);

export interface ToggleProps extends BaseToggle.Props {
  variant?: ToggleVariant;
  size?: ToggleSize;
}

export interface ToggleGroupProps extends BaseToggleGroup.Props {
  variant?: ToggleVariant;
  size?: ToggleSize;
}

const GROUP_BASE_CLASSES =
  'inline-flex min-w-0 items-center data-[orientation=vertical]:flex-col data-[orientation=vertical]:items-stretch data-[disabled]:pointer-events-none';

const GROUP_VARIANT_CLASSES: Record<ToggleVariant, string> = {
  pill: 'flex-wrap gap-1.5',
  segmented:
    'gap-0.5 rounded-full border border-[var(--ae-control-track-border)] bg-[var(--ae-control-track-bg)] p-[3px] backdrop-blur-[18px] backdrop-saturate-[160%]',
  'segmented-pill':
    'gap-0.5 rounded-full border border-[var(--ae-control-track-border)] bg-[var(--ae-control-track-bg)] p-[3px] backdrop-blur-[18px] backdrop-saturate-[160%]',
};

const TOGGLE_BASE_CLASSES =
  'inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 font-medium whitespace-nowrap select-none transition-[background-color,border-color,box-shadow,color,opacity,scale] duration-200 ease-[var(--ae-ease-spring)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-canvas data-[disabled]:pointer-events-none data-[disabled]:opacity-50 motion-reduce:transition-none';

const TOGGLE_VARIANT_CLASSES: Record<ToggleVariant, string> = {
  pill: 'rounded-full border border-border bg-surface text-ink-muted hover:border-accent-border hover:text-ink data-[pressed]:border-transparent data-[pressed]:bg-accent data-[pressed]:text-canvas',
  segmented:
    'rounded-full border border-transparent bg-transparent text-ink-muted hover:text-ink data-[pressed]:border-[var(--ae-control-segment-border)] data-[pressed]:bg-[var(--ae-control-segment-bg)] data-[pressed]:text-ink data-[pressed]:shadow-[var(--ae-control-segment-shadow)]',
  'segmented-pill':
    'rounded-full border border-transparent bg-transparent text-ink-muted hover:text-ink data-[pressed]:border-[var(--ae-control-segment-border)] data-[pressed]:bg-[var(--ae-control-segment-bg)] data-[pressed]:text-ink data-[pressed]:shadow-[var(--ae-control-segment-shadow)]',
};

const TOGGLE_SIZE_CLASSES: Record<ToggleSize, string> = {
  sm: 'h-7 px-2.5 text-xs',
  md: 'h-8 px-3 text-sm',
  touch: 'h-12 px-4 text-base touch-manipulation [-webkit-tap-highlight-color:transparent]',
};

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

export function ToggleGroup({
  variant = 'segmented',
  size = 'md',
  className,
  ...props
}: ToggleGroupProps) {
  const baseClasses = cn(GROUP_BASE_CLASSES, GROUP_VARIANT_CLASSES[variant]);
  return (
    <ToggleGroupContext.Provider value={{ variant, size }}>
      <BaseToggleGroup
        data-variant={variant}
        data-size={size}
        className={mergeClassName(baseClasses, className)}
        {...props}
      />
    </ToggleGroupContext.Provider>
  );
}

export function Toggle({
  variant,
  size,
  className,
  ...props
}: ToggleProps) {
  const group = useContext(ToggleGroupContext);
  const resolvedVariant = variant ?? group?.variant ?? 'pill';
  const resolvedSize = size ?? group?.size ?? 'md';
  const baseClasses = cn(
    TOGGLE_BASE_CLASSES,
    TOGGLE_VARIANT_CLASSES[resolvedVariant],
    TOGGLE_SIZE_CLASSES[resolvedSize],
  );
  return (
    <BaseToggle
      data-variant={resolvedVariant}
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}
