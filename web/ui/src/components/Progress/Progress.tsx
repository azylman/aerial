import { createContext, useContext } from 'react';
import { Progress as BaseProgress } from '@base-ui/react/progress';
import { cn } from '../../lib/cn';

export type ProgressSize = 'sm' | 'md';
export type ProgressTone = 'accent' | 'ok' | 'warn' | 'danger';

interface ProgressContextValue {
  size: ProgressSize;
  tone: ProgressTone;
}

const ProgressContext = createContext<ProgressContextValue>({ size: 'md', tone: 'accent' });

export interface ProgressRootProps extends BaseProgress.Root.Props {
  size?: ProgressSize;
  tone?: ProgressTone;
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
  sm: 'text-xs',
  md: 'text-sm',
};

const VALUE_SIZE_CLASSES: Record<ProgressSize, string> = {
  sm: 'text-xs',
  md: 'text-sm',
};

const TRACK_BASE_CLASSES =
  'relative w-full overflow-visible rounded-full border border-[var(--ae-control-well-border)] bg-[var(--ae-control-well-bg)] shadow-[var(--ae-control-well-shadow)] data-[indeterminate]:overflow-hidden';

const TRACK_SIZE_CLASSES: Record<ProgressSize, string> = {
  sm: 'h-1.5',
  md: 'h-2.5',
};

const INDICATOR_BASE_CLASSES =
  'h-full rounded-full bg-[image:var(--ae-control-fill-sheen)] transition-[width,background-color] duration-200 ease-out data-[indeterminate]:w-2/5 data-[indeterminate]:ae-progress-indeterminate motion-reduce:transition-none motion-reduce:animate-none';

const INDICATOR_TONE_CLASSES: Record<ProgressSize, Record<ProgressTone, string>> = {
  md: {
    accent:
      'bg-accent shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-alpha))]',
    ok: 'bg-ok shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-ok-rgb)/var(--ae-control-fill-glow-alpha))]',
    warn: 'bg-warn shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-warn-rgb)/var(--ae-control-fill-glow-alpha))]',
    danger:
      'bg-danger shadow-[var(--ae-control-fill-rim),0_0_12px_-1px_rgb(var(--ae-danger-rgb)/var(--ae-control-fill-glow-alpha))]',
  },
  sm: {
    accent:
      'bg-accent shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    ok: 'bg-ok shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-ok-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    warn: 'bg-warn shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-warn-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
    danger:
      'bg-danger shadow-[var(--ae-control-fill-rim),0_0_8px_-1px_rgb(var(--ae-danger-rgb)/var(--ae-control-fill-glow-sm-alpha))]',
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
  className,
  ...props
}: ProgressRootProps) {
  return (
    <ProgressContext.Provider value={{ size, tone }}>
      <BaseProgress.Root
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

function ProgressIndicator({ tone, className, ...props }: ProgressIndicatorProps) {
  const { size, tone: inheritedTone } = useContext(ProgressContext);
  const resolvedTone = tone ?? inheritedTone;
  const baseClasses = cn(INDICATOR_BASE_CLASSES, INDICATOR_TONE_CLASSES[size][resolvedTone]);
  return (
    <BaseProgress.Indicator
      data-size={size}
      data-tone={resolvedTone}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

export const Progress = {
  Root: ProgressRoot,
  Label: ProgressLabel,
  Track: ProgressTrack,
  Indicator: ProgressIndicator,
  Value: ProgressValue,
};
