import { createContext, useContext } from 'react';
import { Progress as BaseProgress } from '@base-ui/react/progress';
import { cn, mergeClassName } from '../../lib/cn';
import {
  BAR_HALO_TONE_CLASSES,
  BAR_INDICATOR_SHEEN_CLASSES,
  BAR_INDICATOR_TRANSITION_CLASSES,
  BAR_LABEL_BASE_CLASSES,
  BAR_ROOT_STACK_CLASSES,
  BAR_TEXT_SIZE_CLASSES,
  BAR_TONE_GLOW_CLASSES,
  BAR_TRACK_BASE_CLASSES,
  BAR_TRACK_SIZE_CLASSES,
  BAR_TRACK_WELL_CLASSES,
  BAR_VALUE_BASE_CLASSES,
} from '../../lib/styles/barStyles';

export type ProgressSize = 'sm' | 'md';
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
  /** Enables the active pulse and shimmer on determinate in-progress bars. Defaults to false. */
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

const TRACK_BASE_CLASSES = cn(
  BAR_TRACK_BASE_CLASSES,
  BAR_TRACK_WELL_CLASSES,
  'overflow-visible data-[indeterminate]:overflow-hidden',
);

const INDICATOR_BASE_CLASSES = cn(
  BAR_INDICATOR_SHEEN_CLASSES,
  BAR_INDICATOR_TRANSITION_CLASSES,
  'relative h-full data-[indeterminate]:w-2/5 data-[indeterminate]:ae-progress-indeterminate motion-reduce:animate-none motion-reduce:transition-none [[data-motion=reduced]_&]:animate-none [[data-motion=reduced]_&]:transition-none',
);

function ProgressRoot({
  size = 'md',
  tone = 'accent',
  active = false,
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
        className={mergeClassName(BAR_ROOT_STACK_CLASSES, className)}
        {...props}
      />
    </ProgressContext.Provider>
  );
}

function ProgressLabel({ className, ...props }: ProgressLabelProps) {
  const { size } = useContext(ProgressContext);
  const baseClasses = cn(BAR_LABEL_BASE_CLASSES, BAR_TEXT_SIZE_CLASSES[size]);
  return <BaseProgress.Label className={mergeClassName(baseClasses, className)} {...props} />;
}

function ProgressValue({ className, ...props }: ProgressValueProps) {
  const { size } = useContext(ProgressContext);
  const baseClasses = cn(BAR_VALUE_BASE_CLASSES, BAR_TEXT_SIZE_CLASSES[size]);
  return <BaseProgress.Value className={mergeClassName(baseClasses, className)} {...props} />;
}

function ProgressTrack({ size, className, ...props }: ProgressTrackProps) {
  const { size: inheritedSize } = useContext(ProgressContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(TRACK_BASE_CLASSES, BAR_TRACK_SIZE_CLASSES[resolvedSize]);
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
    BAR_TONE_GLOW_CLASSES[size][resolvedTone],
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
            className={cn('ae-progress-pulse-halo', BAR_HALO_TONE_CLASSES[size][resolvedTone])}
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
