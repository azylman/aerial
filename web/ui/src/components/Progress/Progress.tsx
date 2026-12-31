import { createContext, useContext } from 'react';
import { Progress as BaseProgress } from '@base-ui/react/progress';
import { cn } from '../../lib/cn';

export type ProgressSize = 'xs' | 'sm' | 'md';
export type ProgressTone = 'accent' | 'ok' | 'info' | 'warn' | 'danger';

interface ProgressContextValue {
  size: ProgressSize;
  tone: ProgressTone;
  isActive: boolean;
}

const ProgressContext = createContext<ProgressContextValue>({
  size: 'md',
  tone: 'accent',
  isActive: false,
});

export interface ProgressRootProps extends BaseProgress.Root.Props {
  size?: ProgressSize;
  tone?: ProgressTone;
  /** Enables the active pulse and shimmer on determinate in-progress bars. Defaults to true. */
  active?: boolean;
}
export type ProgressLabelProps = BaseProgress.Label.Props;
export interface ProgressTrackProps extends BaseProgress.Track.Props {
  size?: ProgressSize;
}
export interface ProgressIndicatorProps extends BaseProgress.Indicator.Props {
  tone?: ProgressTone;
}
export type ProgressValueProps = BaseProgress.Value.Props;

const ROOT_CLASSES = 'flex w-full min-w-0 flex-col gap-1.5';

const LABEL_SIZE_CLASSES: Record<ProgressSize, string> = {
  xs: 'text-[11px]',
  sm: 'text-xs',
  md: 'text-sm',
};

const VALUE_SIZE_CLASSES: Record<ProgressSize, string> = {
  xs: 'text-[11px]',
  sm: 'text-xs',
  md: 'text-sm',
};

const TRACK_BASE_CLASSES =
  'relative w-full overflow-visible rounded-full border border-[var(--ae-control-well-border)] bg-[var(--ae-control-well-bg)] shadow-[var(--ae-control-well-shadow)] data-[indeterminate]:overflow-hidden';

const TRACK_SIZE_CLASSES: Record<ProgressSize, string> = {
  xs: 'h-1',
  sm: 'h-1.5',
  md: 'h-2.5',
};

const INDICATOR_BASE_CLASSES =
  'relative h-full rounded-full bg-[image:var(--ae-control-fill-sheen)] transition-[width,background-color] duration-200 ease-out data-[indeterminate]:w-2/5 data-[indeterminate]:ae-progress-indeterminate motion-reduce:transition-none motion-reduce:animate-none';

const INDICATOR_TONE_CLASSES: Record<ProgressSize, Record<ProgressTone, string>> = {
  md: {
    accent:
      'bg-accent shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-alpha))]',
    ok: 'bg-ok shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-ok-rgb)/var(--ae-control-fill-glow-alpha))]',
    info: 'bg-info shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-info-rgb)/var(--ae-control-fill-glow-alpha))]',
    warn: 'bg-warn shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-warn-rgb)/var(--ae-control-fill-glow-alpha))]',
    danger:
      'bg-danger shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-danger-rgb)/var(--ae-control-fill-glow-alpha))]',
  },
  sm: {
    accent:
      'bg-accent shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    ok: 'bg-ok shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-ok-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    info: 'bg-info shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-info-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    warn: 'bg-warn shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-warn-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    danger:
      'bg-danger shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-danger-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
  },
  xs: {
    accent:
      'bg-accent shadow-[var(--ae-control-fill-rim),0_0_6px_-1px_rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    ok: 'bg-ok shadow-[var(--ae-control-fill-rim),0_0_6px_-1px_rgb(var(--ae-ok-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    info: 'bg-info shadow-[var(--ae-control-fill-rim),0_0_6px_-1px_rgb(var(--ae-info-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    warn: 'bg-warn shadow-[var(--ae-control-fill-rim),0_0_6px_-1px_rgb(var(--ae-warn-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    danger:
      'bg-danger shadow-[var(--ae-control-fill-rim),0_0_6px_-1px_rgb(var(--ae-danger-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
  },
};

const HALO_TONE_CLASSES: Record<ProgressSize, Record<ProgressTone, string>> = {
  md: {
    accent: 'shadow-[0_0_18px_2px_rgb(var(--ae-accent-rgb)/var(--ae-progress-pulse-glow-alpha))]',
    ok: 'shadow-[0_0_18px_2px_rgb(var(--ae-ok-rgb)/var(--ae-progress-pulse-glow-alpha))]',
    info: 'shadow-[0_0_18px_2px_rgb(var(--ae-info-rgb)/var(--ae-progress-pulse-glow-alpha))]',
    warn: 'shadow-[0_0_18px_2px_rgb(var(--ae-warn-rgb)/var(--ae-progress-pulse-glow-alpha))]',
    danger: 'shadow-[0_0_18px_2px_rgb(var(--ae-danger-rgb)/var(--ae-progress-pulse-glow-alpha))]',
  },
  sm: {
    accent: 'shadow-[0_0_12px_1px_rgb(var(--ae-accent-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    ok: 'shadow-[0_0_12px_1px_rgb(var(--ae-ok-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    info: 'shadow-[0_0_12px_1px_rgb(var(--ae-info-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    warn: 'shadow-[0_0_12px_1px_rgb(var(--ae-warn-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    danger: 'shadow-[0_0_12px_1px_rgb(var(--ae-danger-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
  },
  xs: {
    accent: 'shadow-[0_0_8px_1px_rgb(var(--ae-accent-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    ok: 'shadow-[0_0_8px_1px_rgb(var(--ae-ok-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    info: 'shadow-[0_0_8px_1px_rgb(var(--ae-info-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    warn: 'shadow-[0_0_8px_1px_rgb(var(--ae-warn-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
    danger: 'shadow-[0_0_8px_1px_rgb(var(--ae-danger-rgb)/var(--ae-progress-pulse-glow-sm-alpha))]',
  },
};

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function ProgressRoot({
  size = 'md',
  tone = 'accent',
  active = true,
  value,
  min = 0,
  max = 100,
  className,
  ...props
}: ProgressRootProps) {
  const isActive =
    active && typeof value === 'number' && Number.isFinite(value) && value > min && value < max;
  return (
    <ProgressContext.Provider value={{ size, tone, isActive }}>
      <BaseProgress.Root
        value={value}
        min={min}
        max={max}
        data-size={size}
        data-tone={tone}
        className={mergeClassName(ROOT_CLASSES, className)}
        {...props}
      />
    </ProgressContext.Provider>
  );
}

function ProgressLabel({ className, ...props }: ProgressLabelProps) {
  const { size } = useContext(ProgressContext);
  const baseClasses = cn('font-medium text-ink', LABEL_SIZE_CLASSES[size]);
  return <BaseProgress.Label className={mergeClassName(baseClasses, className)} {...props} />;
}

function ProgressValue({ className, ...props }: ProgressValueProps) {
  const { size } = useContext(ProgressContext);
  const baseClasses = cn('tabular-nums text-ink-muted', VALUE_SIZE_CLASSES[size]);
  return <BaseProgress.Value className={mergeClassName(baseClasses, className)} {...props} />;
}

function ProgressTrack({ size, className, ...props }: ProgressTrackProps) {
  const { size: inheritedSize } = useContext(ProgressContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(TRACK_BASE_CLASSES, TRACK_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseProgress.Track
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function ProgressIndicator({ tone, className, children, ...props }: ProgressIndicatorProps) {
  const { size, tone: inheritedTone, isActive } = useContext(ProgressContext);
  const resolvedTone = tone ?? inheritedTone;
  const baseClasses = cn(
    INDICATOR_BASE_CLASSES,
    INDICATOR_TONE_CLASSES[size][resolvedTone],
    isActive && 'ae-progress-active-pulse',
  );
  return (
    <BaseProgress.Indicator
      data-size={size}
      data-tone={resolvedTone}
      data-active={isActive ? '' : undefined}
      className={mergeClassName(baseClasses, className)}
      {...props}
    >
      {isActive ? (
        <>
          <span
            className={cn('ae-progress-pulse-halo', HALO_TONE_CLASSES[size][resolvedTone])}
            aria-hidden="true"
          />
          <span className="ae-progress-pulse-sheen" aria-hidden="true" />
          <span className="ae-progress-shimmer-clip" aria-hidden="true">
            <span className="ae-progress-shimmer-beam" />
          </span>
        </>
      ) : null}
      {children}
    </BaseProgress.Indicator>
  );
}

export const Progress = {
  Root: ProgressRoot,
  Label: ProgressLabel,
  Track: ProgressTrack,
  Indicator: ProgressIndicator,
  Value: ProgressValue,
};
