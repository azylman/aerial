import { createContext, useContext } from 'react';
import { Meter as BaseMeter } from '@base-ui/react/meter';
import { cn, mergeClassName } from '../../lib/cn';
import {
  BAR_INDICATOR_SHEEN_CLASSES,
  BAR_INDICATOR_TRANSITION_CLASSES,
  BAR_LABEL_BASE_CLASSES,
  BAR_ROOT_STACK_CLASSES,
  BAR_TEXT_SIZE_CLASSES,
  BAR_TONE_BG_CLASSES,
  BAR_TRACK_BASE_CLASSES,
  BAR_TRACK_SIZE_CLASSES,
  BAR_TRACK_WELL_CLASSES,
  BAR_VALUE_BASE_CLASSES,
} from '../../lib/styles/barStyles';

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

const TRACK_BASE_CLASSES = cn(BAR_TRACK_BASE_CLASSES, BAR_TRACK_WELL_CLASSES, 'overflow-hidden');

const INDICATOR_BASE_CLASSES = cn(
  BAR_INDICATOR_SHEEN_CLASSES,
  BAR_INDICATOR_TRANSITION_CLASSES,
  'h-full shadow-[var(--ae-control-fill-rim)]',
);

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
        className={mergeClassName(BAR_ROOT_STACK_CLASSES, className)}
        {...props}
      />
    </MeterContext.Provider>
  );
}

function MeterLabel({ className, ...props }: MeterLabelProps) {
  const { size } = useContext(MeterContext);
  const baseClasses = cn(BAR_LABEL_BASE_CLASSES, BAR_TEXT_SIZE_CLASSES[size]);
  return <BaseMeter.Label className={mergeClassName(baseClasses, className)} {...props} />;
}

function MeterValue({ className, ...props }: MeterValueProps) {
  const { size } = useContext(MeterContext);
  const baseClasses = cn(BAR_VALUE_BASE_CLASSES, BAR_TEXT_SIZE_CLASSES[size]);
  return <BaseMeter.Value className={mergeClassName(baseClasses, className)} {...props} />;
}

function MeterTrack({ size, className, ...props }: MeterTrackProps) {
  const { size: inheritedSize } = useContext(MeterContext);
  const resolvedSize = size ?? inheritedSize;
  const baseClasses = cn(TRACK_BASE_CLASSES, BAR_TRACK_SIZE_CLASSES[resolvedSize]);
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
  const baseClasses = cn(INDICATOR_BASE_CLASSES, BAR_TONE_BG_CLASSES[resolvedTone]);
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
