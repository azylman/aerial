import { createContext, useContext } from 'react';
import { Meter as BaseMeter } from '@base-ui/react/meter';
import { cn } from '../../lib/cn';

export type MeterSize = 'sm' | 'md';
export type MeterTone = 'accent' | 'ok' | 'warn' | 'danger';

interface MeterContextValue {
  size: MeterSize;
  tone: MeterTone;
}

const MeterContext = createContext<MeterContextValue>({ size: 'md', tone: 'accent' });

export interface MeterRootProps extends BaseMeter.Root.Props {
  size?: MeterSize;
  tone?: MeterTone;
}
export type MeterLabelProps = BaseMeter.Label.Props;
export interface MeterTrackProps extends BaseMeter.Track.Props {
  size?: MeterSize;
}
export interface MeterIndicatorProps extends BaseMeter.Indicator.Props {
  tone?: MeterTone;
}
export type MeterValueProps = BaseMeter.Value.Props;

const ROOT_CLASSES = 'flex w-full min-w-0 flex-col gap-1.5';

const LABEL_SIZE_CLASSES: Record<MeterSize, string> = {
  sm: 'text-xs',
  md: 'text-sm',
};

const VALUE_SIZE_CLASSES: Record<MeterSize, string> = {
  sm: 'text-xs',
  md: 'text-sm',
};

const TRACK_BASE_CLASSES =
  'relative w-full overflow-hidden rounded-full border border-[var(--ae-control-well-border)] bg-[var(--ae-control-well-bg)] shadow-[var(--ae-control-well-shadow)]';

const TRACK_SIZE_CLASSES: Record<MeterSize, string> = {
  sm: 'h-1.5',
  md: 'h-2.5',
};

const INDICATOR_BASE_CLASSES =
  'h-full rounded-full bg-[image:var(--ae-control-fill-sheen)] shadow-[var(--ae-control-fill-rim)] transition-[width,background-color] duration-200 ease-out motion-reduce:transition-none';

const INDICATOR_TONE_CLASSES: Record<MeterTone, string> = {
  accent: 'bg-accent',
  ok: 'bg-ok',
  warn: 'bg-warn',
  danger: 'bg-danger',
};

function mergeClassName<S>(
  base: string,
  className: string | ((state: S) => string | undefined) | undefined,
): string | ((state: S) => string) {
  return typeof className === 'function' ? (state) => cn(base, className(state)) : cn(base, className);
}

function MeterRoot({
  size = 'md',
  tone = 'accent',
  className,
  ...props
}: MeterRootProps) {
  return (
    <MeterContext.Provider value={{ size, tone }}>
      <BaseMeter.Root
        data-size={size}
        data-tone={tone}
        className={mergeClassName(ROOT_CLASSES, className)}
        {...props}
      />
    </MeterContext.Provider>
  );
}

function MeterLabel({ className, ...props }: MeterLabelProps) {
  const { size } = useContext(MeterContext);
  const baseClasses = cn('font-medium text-ink', LABEL_SIZE_CLASSES[size]);
  return <BaseMeter.Label className={mergeClassName(baseClasses, className)} {...props} />;
}

function MeterValue({ className, ...props }: MeterValueProps) {
  const { size } = useContext(MeterContext);
  const baseClasses = cn('tabular-nums text-ink-muted', VALUE_SIZE_CLASSES[size]);
  return <BaseMeter.Value className={mergeClassName(baseClasses, className)} {...props} />;
}

function MeterTrack({ size, className, ...props }: MeterTrackProps) {
  const { size: inheritedSize } = useContext(MeterContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(TRACK_BASE_CLASSES, TRACK_SIZE_CLASSES[resolvedSize]);
  return (
    <BaseMeter.Track
      data-size={resolvedSize}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

function MeterIndicator({ tone, className, ...props }: MeterIndicatorProps) {
  const { tone: inheritedTone } = useContext(MeterContext);
  const resolvedTone = tone ?? inheritedTone;
  const baseClasses = cn(INDICATOR_BASE_CLASSES, INDICATOR_TONE_CLASSES[resolvedTone]);
  return (
    <BaseMeter.Indicator
      data-tone={resolvedTone}
      className={mergeClassName(baseClasses, className)}
      {...props}
    />
  );
}

export const Meter = {
  Root: MeterRoot,
  Label: MeterLabel,
  Track: MeterTrack,
  Indicator: MeterIndicator,
  Value: MeterValue,
};
